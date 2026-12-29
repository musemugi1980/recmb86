// SPDX-License-Identifier: MIT
// Copyright (c) 2026 musemugi1980

// recmb86 は MB86 系チューナーを boot0 直接操作方式で稼働させるための
// 検証用テストプログラム。機種ごとの差は internal/mb86 の Target
// プロファイルに閉じ込め、段階ごとの流れは共通化する:
//
//	probe    読み取りだけの確認 (チップ窓、STATE、領域照合)
//	stage    body を書いて読み戻し、復元する (書き込み可否の測定)
//	hooktest フック導入、通常読みと PING/PEEK の確認、復元
//	card     内蔵カードの検出・リセット・ATR・APDU 往復
//	pump     TS 経路 (リング → bulk IN) の確認
//	record   フロントエンドを初期化・選局して実 TS を取得する
package main

import (
	"encoding/binary"
	"encoding/hex"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"strconv"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/musemugi1980/reccommon/isdbt"
	rects "github.com/musemugi1980/reccommon/ts"
	"github.com/musemugi1980/reccommon/usbdev"
	"github.com/musemugi1980/reccommon/usbfs"
	"recmb86/internal/mb86"
)

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	var err error
	switch os.Args[1] {
	case "probe":
		err = cmdProbe(os.Args[2:])
	case "stage":
		err = cmdStage(os.Args[2:])
	case "hooktest":
		err = cmdHooktest(os.Args[2:])
	case "card":
		err = cmdCard(os.Args[2:])
	case "pump":
		err = cmdPump(os.Args[2:])
	case "record":
		err = cmdRecord(os.Args[2:])
	case "fzfe":
		err = cmdFZFE(os.Args[2:])
	case "peek":
		err = cmdPeek(os.Args[2:])
	case "fzscan":
		err = cmdFZScan(os.Args[2:])
	case "dtscan":
		err = cmdDTScan(os.Args[2:])
	case "poke":
		err = cmdPoke(os.Args[2:])
	case "fzprobe2":
		err = cmdFZProbe2(os.Args[2:])
	case "fzprobe3":
		err = cmdFZProbe3(os.Args[2:])
	case "fzprobe4":
		err = cmdFZProbe4(os.Args[2:])
	case "fztune":
		err = cmdFZTune(os.Args[2:])
	case "fzcaptest":
		err = cmdFZCapTest(os.Args[2:])
	case "dump":
		err = cmdDump(os.Args[2:])
	case "tornefe":
		err = cmdTorneFE(os.Args[2:])
	default:
		fmt.Fprintf(os.Stderr, "不明なサブコマンド %q\n", os.Args[1])
		usage()
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "エラー:", err)
		os.Exit(1)
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, "使い方: recmb86 <probe|stage|hooktest|card|pump|record> [オプション]")
	fmt.Fprintln(os.Stderr, "  共通: --target fz|dt295|auto (既定 auto)、--fake、--device パス")
	fmt.Fprintln(os.Stderr, "  fz のみ: --body-addr 0xEB000 (stage / hooktest)、--boot0 ダンプファイル")
}

type commonFlags struct {
	target  string
	fake    bool
	device  string
	bodyAdr string
	boot0   string
}

func addCommon(fs *flag.FlagSet) *commonFlags {
	c := &commonFlags{}
	fs.StringVar(&c.target, "target", "auto", "ターゲット (fz / dt295 / auto)")
	fs.BoolVar(&c.fake, "fake", false, "実機の代わりにフェイク機器で動かす")
	fs.StringVar(&c.device, "device", "", "機器ファイルのパス (/dev/bus/usb/BBB/DDD)")
	fs.StringVar(&c.bodyAdr, "body-addr", "", "FZ の body 配置アドレス (既定は同梱スタブの配置)")
	fs.StringVar(&c.boot0, "boot0", "", "FZ の照合用 boot0 ダンプ (環境変数 RECMB86_BOOT0 でも指定可)")
	return c
}

// loadBoot0 は --boot0 / RECMB86_BOOT0 のダンプを照合用に読み込む。
func loadBoot0(c *commonFlags) error {
	path := c.boot0
	if path == "" {
		path = os.Getenv("RECMB86_BOOT0")
	}
	if path == "" {
		return nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return mb86.LoadBoot0Dump(data)
}

// resolveTarget は --target と --body-addr からターゲットを決める。
// fake で auto のときは fz を使う。
func resolveTarget(c *commonFlags) (mb86.Target, error) {
	if c.target == "auto" {
		if c.bodyAdr != "" {
			return fzWithAddr(c.bodyAdr)
		}
		if c.fake {
			return mb86.NewFZTarget(mb86.FZDefaultBodyAddr), nil
		}
		return nil, nil // 実機は USB ID で決める
	}
	t, err := mb86.FindTarget(c.target)
	if err != nil {
		return nil, err
	}
	if _, isFZ := t.(*mb86.FZTarget); isFZ && c.bodyAdr != "" {
		return fzWithAddr(c.bodyAdr)
	}
	return t, nil
}

func fzWithAddr(s string) (mb86.Target, error) {
	v, err := strconv.ParseUint(s, 0, 32)
	if err != nil {
		return nil, fmt.Errorf("アドレスの形式が違う: %q", s)
	}
	return mb86.NewFZTarget(uint32(v)), nil
}

// cmdTorneFE は torne のフロントエンド調査用: クロック →
// I2C 初期化 → 復調器リセット → DiB 初期化 → 選局を行う。
func cmdTorneFE(args []string) error {
	fs := flag.NewFlagSet("tornefe", flag.ExitOnError)
	c := addCommon(fs)
	var chVal int
	fs.IntVar(&chVal, "channel", 27, "UHF 物理チャンネル (13–52)")
	fs.IntVar(&chVal, "ch", 27, "同上 (--channel の旧名)")
	ch := &chVal
	fs.Parse(args)
	t, w, closeFn, err := openFresh(c)
	if err != nil {
		return err
	}
	defer closeFn()
	if t.Name() != "torne" {
		return fmt.Errorf("tornefe は torne ターゲット専用")
	}
	if err := mb86.TorneClocks(w); err != nil {
		return fmt.Errorf("クロック設定: %w", err)
	}
	fmt.Println("クロック設定をした")
	if err := mb86.TorneI2CInit(w); err != nil {
		return fmt.Errorf("I2C 初期化: %w", err)
	}
	fmt.Println("I2C 初期化をした")
	if err := mb86.TorneResetDemod(w); err != nil {
		return fmt.Errorf("復調器リセット: %w", err)
	}
	fmt.Println("復調器リセットをした")
	d, err := mb86.TorneDibInit(w)
	if err != nil {
		return fmt.Errorf("DiB 初期化: %w", err)
	}
	fmt.Println("DiB 初期化をした")
	freqHz := uint32(473143+(*ch-13)*6000) * 1000
	locked, err := mb86.TorneDibTune(d, freqHz)
	if err != nil {
		return fmt.Errorf("選局: %w", err)
	}
	st, err := mb86.TorneDibReadStatus(d)
	if err != nil {
		return fmt.Errorf("状態読み: %w", err)
	}
	fmt.Printf("選局した: ch%d (%d Hz)、ロック %v、状態 %#02x、C/N %.2f dB、強度 %.1f dBm\n",
		*ch, freqHz, locked, st.Status, float64(st.CnrX100)/100, float64(st.StrengthDbmX1000)/1000)
	if !locked {
		return fmt.Errorf("ロックしなかった (アンテナやチャンネルを確認)")
	}
	return nil
}

// cmdDump は対象外の機器も含め、機器パスを直接指定して窓の範囲を
// ファイルへ読み出す調査用コマンド。チップ窓と STATE も表示する。
func cmdDump(args []string) error {
	fs := flag.NewFlagSet("dump", flag.ExitOnError)
	device := fs.String("device", "", "機器ファイルのパス (/dev/bus/usb/BBB/DDD)")
	from := fs.String("from", "0xE0000", "読み出し開始アドレス")
	length := fs.Int("len", 0x20000, "読み出す長さ")
	out := fs.String("out", "", "出力ファイル")
	fs.Parse(args)
	if *device == "" || *out == "" {
		return fmt.Errorf("--device と --out が必要")
	}
	start, err := strconv.ParseUint(*from, 0, 32)
	if err != nil {
		return fmt.Errorf("アドレスの形式が違う: %q", *from)
	}
	dev, err := usbfs.Open(*device)
	if err != nil {
		return fmt.Errorf("%s を開けない: %w", *device, err)
	}
	if err := dev.Claim(0); err != nil {
		return fmt.Errorf("インターフェース 0 の取得: %w", err)
	}
	w := mb86.NewWindow(dev)
	chip, err := w.Read(0x80000, 8)
	if err != nil {
		return fmt.Errorf("チップ窓の読み取り: %w", err)
	}
	st, err := w.Read(0x82008, 2)
	if err != nil {
		return fmt.Errorf("STATE の読み取り: %w", err)
	}
	fmt.Printf("チップ窓: %q、STATE: 0x%04x\n", string(chip), binary.BigEndian.Uint16(st))
	data := make([]byte, 0, *length)
	for off := 0; off < *length; off += 64 {
		n := 64
		if off+n > *length {
			n = *length - off
		}
		b, err := w.Read(uint32(start)+uint32(off), n)
		if err != nil {
			return fmt.Errorf("0x%x の読み取り: %w", uint32(start)+uint32(off), err)
		}
		data = append(data, b...)
	}
	if err := os.WriteFile(*out, data, 0o644); err != nil {
		return err
	}
	fmt.Printf("%d バイトを %s へ書いた (0x%x から)\n", len(data), *out, start)
	return nil
}

// openTarget はターゲットと窓を開く。target が nil (auto で実機) の
// ときは USB ID から決める。
func openTarget(c *commonFlags, t mb86.Target) (mb86.Target, *mb86.Window, func(), error) {
	if c.fake {
		return t, mb86.NewWindow(mb86.FakeDevice(t)), func() {}, nil
	}
	candidates := mb86.Targets
	if t != nil {
		candidates = []mb86.Target{t}
	}
	for _, cand := range candidates {
		for _, id := range cand.USBIDs() {
			paths, err := usbfs.Find(id)
			if err != nil || len(paths) == 0 {
				continue
			}
			for _, path := range paths {
				if c.device != "" && path != c.device {
					continue
				}
				dev, err := usbfs.Open(path)
				if err != nil {
					return nil, nil, nil, fmt.Errorf("%s を開けない: %w", path, err)
				}
				if err := dev.Claim(0); err != nil {
					return nil, nil, nil, fmt.Errorf("インターフェース 0 の取得: %w", err)
				}
				return cand, mb86.NewWindow(dev), func() {}, nil
			}
		}
	}
	return nil, nil, nil, fmt.Errorf("対象の機器が見つからない (挿した直後の状態で実行すること)")
}

// openFresh は機器を開き、起動直後の状態を確認してから返す。
// 書き込みを伴う段階の前提条件。
func openFresh(c *commonFlags) (mb86.Target, *mb86.Window, func(), error) {
	if err := loadBoot0(c); err != nil {
		return nil, nil, nil, err
	}
	t, err := resolveTarget(c)
	if err != nil {
		return nil, nil, nil, err
	}
	t, w, closeFn, err := openTarget(c, t)
	if err != nil {
		return nil, nil, nil, err
	}
	p, err := mb86.RunProbe(t, w)
	if err != nil {
		closeFn()
		return nil, nil, nil, err
	}
	if !p.Fresh() {
		closeFn()
		return nil, nil, nil, fmt.Errorf("起動直後の boot0 状態ではない (チップ %q、STATE=0x%04x)。挿し直してから実行すること", p.Chip, p.State)
	}
	return t, w, closeFn, nil
}

func cmdProbe(args []string) error {
	fs := flag.NewFlagSet("probe", flag.ExitOnError)
	c := addCommon(fs)
	fs.Parse(args)

	if err := loadBoot0(c); err != nil {
		return err
	}
	t, err := resolveTarget(c)
	if err != nil {
		return err
	}
	t, w, closeFn, err := openTarget(c, t)
	if err != nil {
		return err
	}
	defer closeFn()

	p, err := mb86.RunProbe(t, w)
	if err != nil {
		return err
	}
	fmt.Printf("ターゲット: %s\n", t.Name())
	fmt.Printf("チップ窓: %q (期待 %q)\n", p.Chip, t.Chip())
	fmt.Printf("STATE: 0x%04x\n", p.State)
	for _, r := range p.Results {
		ck := r.Check
		switch {
		case r.Err != nil:
			fmt.Printf("  %-16s 0x%05x (%4d バイト) 読み失敗: %v\n", ck.Name, ck.Addr, ck.Length, r.Err)
		case ck.Expect != nil && r.Match:
			fmt.Printf("  %-16s 0x%05x (%4d バイト) 一致\n", ck.Name, ck.Addr, ck.Length)
		case ck.Expect != nil:
			fmt.Printf("  %-16s 0x%05x (%4d バイト) 不一致\n", ck.Name, ck.Addr, ck.Length)
		default:
			fmt.Printf("  %-16s 0x%05x (%4d バイト) 先頭 % x\n", ck.Name, ck.Addr, ck.Length, r.Data[:min(8, len(r.Data))])
		}
	}
	if p.Fresh() {
		fmt.Println("判定: 起動直後の boot0 状態 (書き込み段階へ進める)")
	} else {
		fmt.Println("判定: 起動直後の状態ではない (書き込み段階は実行しない)")
	}
	return nil
}

func cmdStage(args []string) error {
	fs := flag.NewFlagSet("stage", flag.ExitOnError)
	c := addCommon(fs)
	fs.Parse(args)

	t, w, closeFn, err := openFresh(c)
	if err != nil {
		return err
	}
	defer closeFn()

	orig, err := mb86.SaveOriginals(t, w)
	if err != nil {
		return err
	}
	if err := mb86.InstallBody(t, w); err != nil {
		return fmt.Errorf("body の書き込みに失敗 (この配置先は使えない): %w", err)
	}
	fmt.Printf("ターゲット %s: 0x%x へ body %d バイトを書き、読み戻しが一致した (書き込み可能な領域)\n",
		t.Name(), t.BodyAddr(), len(t.Body()))
	if err := mb86.Restore(t, w, orig); err != nil {
		return fmt.Errorf("原状への復元に失敗: %w", err)
	}
	fmt.Println("原状へ復元した")
	return nil
}

func cmdHooktest(args []string) error {
	fs := flag.NewFlagSet("hooktest", flag.ExitOnError)
	c := addCommon(fs)
	fs.Parse(args)

	// FZ はスタブのジャンプ先と配置が一致している必要がある
	if c.bodyAdr != "" {
		t, err := fzWithAddr(c.bodyAdr)
		if err != nil {
			return err
		}
		if t.BodyAddr() != mb86.FZDefaultBodyAddr {
			return fmt.Errorf("同梱スタブのジャンプ先は 0x%x。違う配置は tools/build_body.sh で組み立て直すこと", mb86.FZDefaultBodyAddr)
		}
	}

	t, w, closeFn, err := openFresh(c)
	if err != nil {
		return err
	}
	defer closeFn()

	orig, err := mb86.SaveOriginals(t, w)
	if err != nil {
		return err
	}
	restore := func() {
		if rerr := mb86.Restore(t, w, orig); rerr != nil {
			fmt.Fprintln(os.Stderr, "警告: 復元に失敗した。挿し直しが必要:", rerr)
		} else {
			fmt.Println("原状へ復元した")
		}
	}

	if err := mb86.InstallBody(t, w); err != nil {
		return fmt.Errorf("body の書き込み: %w", err)
	}
	fmt.Println("body を書き込んだ")
	if err := t.InstallHook(w); err != nil {
		restore()
		return fmt.Errorf("フックの書き込み: %w", err)
	}
	fmt.Println("フックを差した")

	// フック後も通常の窓読みが生きていること
	chip, err := w.Read(mb86.AddrChipWindow, 8)
	if err != nil {
		restore()
		return fmt.Errorf("フック後のチップ窓読みに失敗: %w", err)
	}
	fmt.Printf("フック後の通常読み: チップ窓 %q\n", string(chip))

	// PING
	resp, err := t.Exchange(w, mb86.BuildPacket(t, 1, mb86.OpPing, 0, 0))
	if err != nil {
		restore()
		return fmt.Errorf("PING の交換に失敗: %w", err)
	}
	fmt.Printf("PING 応答: 状態 %d、+12 %d、+20 %d、連番 %d\n",
		mb86.PacketWord(resp, 8), mb86.PacketWord(resp, 12), mb86.PacketWord(resp, 20), mb86.PacketWord(resp, 4))
	if !c.fake {
		if mb86.PacketWord(resp, 8) != mb86.StatusOK || mb86.PacketWord(resp, 12) != 1 || mb86.PacketWord(resp, 20) != 1 {
			restore()
			return fmt.Errorf("PING 応答が期待と違う (body が動いていない可能性)")
		}
		if t.Name() == "dt295" {
			// DT295 の body は PEEK の代わりに MEMTEST を持つ
			resp, err = t.Exchange(w, mb86.BuildPacket(t, 2, mb86.OpMemTest, 0, 0))
			if err != nil {
				restore()
				return fmt.Errorf("MEMTEST の交換に失敗: %w", err)
			}
			fmt.Printf("MEMTEST 応答: 状態 %d、読み戻し 0x%08x\n", mb86.PacketWord(resp, 8), mb86.PacketWord(resp, 24))
			if mb86.PacketWord(resp, 8) != mb86.StatusOK {
				restore()
				return fmt.Errorf("MEMTEST の状態が OK でない")
			}
		} else {
			// PEEK で STATE を読む。body は CPU アドレスを直接参照する
			// ので、窓アドレスを boot0 の変換規則で CPU アドレスへ
			// 直してから渡す (STATE の窓 0x82008 → CPU 0xF02008)。
			// 照合のため、窓経由で読んだ STATE (16 ビット) が PEEK で
			// 読んだ語の上位 16 ビットと一致することも確認する。
			state16, err := w.ReadU16BE(t.StateAddr())
			if err != nil {
				restore()
				return fmt.Errorf("PEEK 前の STATE 読みに失敗: %w", err)
			}
			resp, err = t.Exchange(w, mb86.BuildPacket(t, 2, mb86.OpPeek, mb86.CPUAddrForWindow(t.StateAddr()), 0))
			if err != nil {
				restore()
				return fmt.Errorf("PEEK の交換に失敗: %w", err)
			}
			fmt.Printf("PEEK 応答: 状態 %d、STATE の語 0x%08x (窓読み STATE 0x%04x)\n",
				mb86.PacketWord(resp, 8), mb86.PacketWord(resp, 24), state16)
			if mb86.PacketWord(resp, 8) != mb86.StatusOK {
				restore()
				return fmt.Errorf("PEEK の状態が OK でない")
			}
			if uint32(state16) != mb86.PacketWord(resp, 24)>>16 {
				restore()
				return fmt.Errorf("PEEK で読んだ語の上位が STATE と違う (アドレス変換の疑い)")
			}
		}
	}
	restore()
	return nil
}

// cmdCard は内蔵カードリーダーの確認 (DT295 系のみ):
// 検出 → リセット → ATR → 電源切断。
func cmdCard(args []string) error {
	fs := flag.NewFlagSet("card", flag.ExitOnError)
	c := addCommon(fs)
	apduHex := fs.String("apdu", "", "ATR の後に T=1 で送る APDU (16 進、例: 9032000000)")
	fs.Parse(args)

	var apdu []byte
	if *apduHex != "" {
		b, err := hex.DecodeString(*apduHex)
		if err != nil {
			return fmt.Errorf("--apdu の 16 進が違う: %w", err)
		}
		apdu = b
	}

	t, w, closeFn, err := openFresh(c)
	if err != nil {
		return err
	}
	defer closeFn()
	if !t.HasCard() {
		return fmt.Errorf("ターゲット %s は内蔵カードリーダーを持たない", t.Name())
	}
	present, err := mb86.CardDetect(w, t)
	if err != nil {
		return fmt.Errorf("カード検出: %w", err)
	}
	fmt.Printf("カード検出: %v\n", present)
	if !present {
		return nil
	}
	if err := mb86.CardReset(w, t); err != nil {
		return fmt.Errorf("カードのリセット: %w", err)
	}
	fmt.Println("カードへ電源投入とリセットをした")
	atr, err := mb86.CardReadATR(w, 2*time.Second)
	if err != nil {
		_ = mb86.CardPowerDownFor(w, t)
		return fmt.Errorf("ATR の読み: %w", err)
	}
	fmt.Printf("ATR (%d バイト): % x\n", len(atr), atr)
	if apdu != nil {
		resp, err := mb86.CardAPDU(w, atr, apdu)
		if err != nil {
			_ = mb86.CardPowerDownFor(w, t)
			return fmt.Errorf("APDU の往復: %w", err)
		}
		fmt.Printf("APDU 応答 (%d バイト): % x\n", len(resp), resp)
		if len(resp) >= 2 {
			fmt.Printf("SW: %02x %02x\n", resp[len(resp)-2], resp[len(resp)-1])
		}
	}
	if err := mb86.CardPowerDownFor(w, t); err != nil {
		return fmt.Errorf("カードの電源切断: %w", err)
	}
	fmt.Println("カードの電源を切った")
	return nil
}

// cmdPump は TS 経路の確認 (DT295 系のみ): MEMTEST で SDRAM の
// 到達性を見て、bulk IN の受信を先に始めてから PUMP でリングから
// bulk IN の FIFO へ送り、届いたバイト数を数える。フロントエンド
// 未設定ではリングの中身は未初期化の SDRAM で、TS としては扱わない。
func cmdPump(args []string) error {
	fs := flag.NewFlagSet("pump", flag.ExitOnError)
	c := addCommon(fs)
	fs.Parse(args)

	t, w, closeFn, err := openFresh(c)
	if err != nil {
		return err
	}
	defer closeFn()
	if t.Name() != "dt295" {
		return fmt.Errorf("pump は dt295 ターゲット専用")
	}
	orig, err := mb86.SaveOriginals(t, w)
	if err != nil {
		return err
	}
	restore := func() {
		if rerr := mb86.Restore(t, w, orig); rerr != nil {
			fmt.Fprintln(os.Stderr, "警告: 復元に失敗した。挿し直しが必要:", rerr)
		} else {
			fmt.Println("原状へ復元した")
		}
	}
	if err := mb86.InstallBody(t, w); err != nil {
		return fmt.Errorf("body の書き込み: %w", err)
	}
	if err := t.InstallHook(w); err != nil {
		restore()
		return fmt.Errorf("フックの書き込み: %w", err)
	}
	fmt.Println("フックを差した")

	resp, err := t.Exchange(w, mb86.BuildPacket(t, 1, mb86.OpMemTest, 0, 0))
	if err != nil {
		restore()
		return fmt.Errorf("MEMTEST の交換: %w", err)
	}
	fmt.Printf("MEMTEST: 状態 %d、読み戻し 0x%08x\n", mb86.PacketWord(resp, 8), mb86.PacketWord(resp, 24))
	if !c.fake && mb86.PacketWord(resp, 8) != mb86.StatusOK {
		restore()
		return fmt.Errorf("MEMTEST が失敗 (SDRAM へ届いていない可能性)")
	}

	// bulk IN (0x81) の受信は PUMP より先に始める。機器側の EP1 は
	// 2 単位ぶんしか溜められず、ホストが受けていないと送信可ビット
	// が戻らずに PUMP が待ち上限で止まる (実機で確認済み)。
	// px4_drv の Linux 版も、bulk の URB を常時投げてからポンプの
	// スレッドを回す順序になっている。URB は 512 バイト単位:
	// 大きな 1 回読みでは、512 の倍数のデータは短パケットが来ず
	// URB が完了しない。
	const packets = 4
	chunks, stopStream, err := w.StartBulkIn(0x81, 8, 512, 16)
	if err != nil {
		if !c.fake {
			restore()
			return fmt.Errorf("bulk 受信の開始: %w", err)
		}
		fmt.Printf("bulk 受信は使えない (フェイク): %v\n", err)
	}

	// PUMP の引数: +12 パケット数、+16 FIFO 待ち上限、+20 リング位置
	pkt := mb86.BuildPacket(t, 2, mb86.OpPump, packets, 0x200000)
	binary.BigEndian.PutUint32(pkt[20:], 0x8138EC00) // リング先頭
	resp, err = t.Exchange(w, pkt)
	if err != nil {
		if stopStream != nil {
			stopStream()
		}
		restore()
		return fmt.Errorf("PUMP の交換: %w", err)
	}
	fmt.Printf("PUMP: 状態 %d、送出 %d 単位、次の読み出し位置 0x%08x\n",
		mb86.PacketWord(resp, 8), mb86.PacketWord(resp, 12), mb86.PacketWord(resp, 16))

	// 先に投げておいた受信から、届いたバイト数を数える
	total := 0
	if chunks != nil {
		deadline := time.After(3 * time.Second)
		for total < packets*512 {
			select {
			case chunk, ok := <-chunks:
				if !ok {
					fmt.Println("bulk 受信が終わった")
					goto counted
				}
				total += len(chunk)
			case <-deadline:
				fmt.Println("bulk 受信: 3 秒で打ち切り")
				goto counted
			}
		}
	counted:
		stopStream()
	}
	fmt.Printf("bulk IN 0x81: %d バイト読んだ (期待 %d バイト = %d 単位ぶん)\n", total, packets*512, packets)
	restore()
	return nil
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// cmdPeek は窓からの読み取りだけの確認 (アドレス空間調査用)。
func cmdPeek(args []string) error {
	fs := flag.NewFlagSet("peek", flag.ExitOnError)
	c := addCommon(fs)
	addrStr := fs.String("addr", "", "読むアドレス (16 進)")
	length := fs.Int("len", 16, "読むバイト数")
	fs.Parse(args)

	addr64, err := strconv.ParseUint(*addrStr, 0, 32)
	if err != nil {
		return fmt.Errorf("アドレスの解釈: %w", err)
	}
	_, w, closeFn, err := openFresh(c)
	if err != nil {
		return err
	}
	defer closeFn()
	data, err := w.Read(uint32(addr64), *length)
	if err != nil {
		return err
	}
	fmt.Printf("0x%06x: % x\n", addr64, data)
	return nil
}

// cmdPoke は窓からの書き込み 1 件だけを行う調査コマンド。
// 書き込みのあと STATE を読み直して、機器が応答するかを報告する。
// mode: plain32 (語書き) / mask32 (マスク付き) / hi16 (上位半語マスク付き)
func cmdPoke(args []string) error {
	fs := flag.NewFlagSet("poke", flag.ExitOnError)
	c := addCommon(fs)
	addrStr := fs.String("addr", "", "書くアドレス (16 進)")
	valueStr := fs.String("value", "", "値 (16 進)")
	maskStr := fs.String("mask", "", "マスク (16 進、mask32 のみ)")
	mode := fs.String("mode", "plain32", "plain32 / mask32 / hi16")
	fs.Parse(args)

	parse := func(s string) (uint32, error) {
		v, err := strconv.ParseUint(s, 0, 32)
		return uint32(v), err
	}
	addr, err := parse(*addrStr)
	if err != nil {
		return fmt.Errorf("アドレスの解釈: %w", err)
	}
	value, err := parse(*valueStr)
	if err != nil {
		return fmt.Errorf("値の解釈: %w", err)
	}
	_, w, closeFn, err := openFresh(c)
	if err != nil {
		return err
	}
	defer closeFn()
	switch *mode {
	case "plain32":
		err = w.WriteU32BE(addr, value)
	case "mask32":
		var mask uint32
		mask, err = parse(*maskStr)
		if err == nil {
			err = w.WriteMasked32(addr, value, mask)
		}
	case "hi16":
		err = w.Write16Hi(addr, uint16(value))
	default:
		return fmt.Errorf("不明な mode %q", *mode)
	}
	if err != nil {
		return fmt.Errorf("書き込み: %w", err)
	}
	state, err := w.ReadU16BE(0x82008)
	if err != nil {
		return fmt.Errorf("書けたが、その後の STATE 読みが失敗: %w", err)
	}
	fmt.Printf("0x%06x へ %s で 0x%08x を書いた。STATE 0x%04x (応答あり)\n", addr, *mode, value, state)
	return nil
}

// cmdFZProbe2 は FZ の段階確認を 1 プロセスで行う: 安全と分かった
// 段から順に進め、各段のあと STATE で生存を確かめる。0xFD8010 には
// 触らない (FZ では機器が応答しなくなることを確認済み)。
func cmdFZProbe2(args []string) error {
	fs := flag.NewFlagSet("fzprobe2", flag.ExitOnError)
	c := addCommon(fs)
	fs.Parse(args)

	t, w, closeFn, err := openFresh(c)
	if err != nil {
		return err
	}
	defer closeFn()
	if t.Name() != "fz" {
		return fmt.Errorf("fzprobe2 は fz ターゲット専用")
	}
	alive := func(step string) bool {
		if _, err := w.ReadU16BE(0x82008); err != nil {
			fmt.Printf("%s のあと応答なし: %v\n", step, err)
			return false
		}
		fmt.Printf("%s: 応答あり\n", step)
		return true
	}
	if err := mb86.FZSetGPIO(w); err != nil {
		return fmt.Errorf("GPIO 設定: %w", err)
	}
	if !alive("GPIO 設定") {
		return nil
	}
	if err := w.WriteMasked32(0xF10114, 0x80080000, 0xFFFF0000); err != nil {
		return fmt.Errorf("0xF10114: %w", err)
	}
	if !alive("0xF10114 上位半語 = 0x8008") {
		return nil
	}
	if err := w.Write16Hi(0xF10118, 0xFFFF); err != nil {
		return fmt.Errorf("0xF10118: %w", err)
	}
	if !alive("0xF10118 クロックゲート全開") {
		return nil
	}
	if err := w.WriteU32BE(0xD01044, 0x00BC0000); err != nil {
		return fmt.Errorf("取り込みブロックへの書き: %w", err)
	}
	if back, err := w.ReadU32BE(0xD01044); err != nil {
		return fmt.Errorf("取り込みブロックの読み: %w", err)
	} else {
		fmt.Printf("取り込みブロック 0xD01044 の読み戻し: 0x%08x (保持 %v)\n", back, back == 0x00BC0000)
	}
	if err := mb86.FZI2CClockInit(w); err != nil {
		return fmt.Errorf("I2C クロック設定: %w", err)
	}
	if !alive("I2C クロック設定 (FD8FF8/FF4/FE8/FE4)") {
		return nil
	}
	// コントローラが応答するか、アドレス走査
	var found []byte
	for addr := byte(0x08); addr <= 0x77; addr++ {
		ack, err := mb86.FZI2CTryAddress(w, addr)
		if err != nil {
			fmt.Printf("アドレス 0x%02x で走査が止まった: %v\n", addr, err)
			break
		}
		if ack {
			found = append(found, addr)
		}
	}
	fmt.Printf("ACK があったアドレス: % x\n", found)
	return nil
}

// cmdFZProbe3 は I2C コントローラの有効化 (FD8010/FD8014 は
// 読み→計算→語書き) を試し、アドレス走査まで進める。
// fzprobe2 の段 (GPIO/ゲート/クロック) は含まない。
func cmdFZProbe3(args []string) error {
	fs := flag.NewFlagSet("fzprobe3", flag.ExitOnError)
	c := addCommon(fs)
	fs.Parse(args)

	t, w, closeFn, err := openFresh(c)
	if err != nil {
		return err
	}
	defer closeFn()
	if t.Name() != "fz" {
		return fmt.Errorf("fzprobe3 は fz ターゲット専用")
	}
	if err := mb86.FZI2CEnable(w); err != nil {
		return fmt.Errorf("I2C 有効化: %w", err)
	}
	if _, err := w.ReadU16BE(0x82008); err != nil {
		return fmt.Errorf("有効化のあと応答なし: %w", err)
	}
	fmt.Println("I2C 有効化をした (応答あり)")
	var found []byte
	for addr := byte(0x08); addr <= 0x77; addr++ {
		ack, err := mb86.FZI2CTryAddress(w, addr)
		if err != nil {
			fmt.Printf("アドレス 0x%02x で走査が止まった: %v\n", addr, err)
			break
		}
		if ack {
			found = append(found, addr)
		}
	}
	fmt.Printf("ACK があったアドレス: % x\n", found)
	for _, addr := range found {
		if v, err := mb86.FZI2CBusTransfer(w, addr, []byte{0x80}, 1); err == nil {
			fmt.Printf("  0x%02x: レジスタ 0x80 → 0x%02x\n", addr, v[0])
		}
	}
	return nil
}

// cmdFZProbe4 は常駐ファームウェアの SoC 初期化表を再生し、
// I2C のアドレス走査まで進める。
func cmdFZProbe4(args []string) error {
	fs := flag.NewFlagSet("fzprobe4", flag.ExitOnError)
	c := addCommon(fs)
	fs.Parse(args)

	t, w, closeFn, err := openFresh(c)
	if err != nil {
		return err
	}
	defer closeFn()
	if t.Name() != "fz" {
		return fmt.Errorf("fzprobe4 は fz ターゲット専用")
	}
	if err := mb86.FZSoCReplay(w); err != nil {
		return fmt.Errorf("SoC 初期化表の再生: %w", err)
	}
	if _, err := w.ReadU16BE(0x82008); err != nil {
		return fmt.Errorf("再生のあと応答なし: %w", err)
	}
	fmt.Println("SoC 初期化表を再生した (応答あり)")
	var found []byte
	for addr := byte(0x08); addr <= 0x77; addr++ {
		ack, err := mb86.FZI2CTryAddress(w, addr)
		if err != nil {
			fmt.Printf("アドレス 0x%02x で走査が止まった: %v\n", addr, err)
			break
		}
		if ack {
			found = append(found, addr)
		}
	}
	fmt.Printf("ACK があったアドレス: % x\n", found)
	for _, addr := range found {
		if v, err := mb86.FZI2CBusTransfer(w, addr, []byte{0x80}, 1); err == nil {
			fmt.Printf("  0x%02x: レジスタ 0x80 → 0x%02x\n", addr, v[0])
		}
	}
	return nil
}

// cmdFZTune は SoC 初期化表の再生 → フロントエンド初期化 →
// 選局までを行い、ロックと信号強度の生値を報告する。
func cmdFZTune(args []string) error {
	fs := flag.NewFlagSet("fztune", flag.ExitOnError)
	c := addCommon(fs)
	var chVal int
	fs.IntVar(&chVal, "channel", 27, "UHF チャンネル")
	fs.IntVar(&chVal, "ch", 27, "同上 (--channel の旧名)")
	ch := &chVal
	fs.Parse(args)

	t, w, closeFn, err := openFresh(c)
	if err != nil {
		return err
	}
	defer closeFn()
	if t.Name() != "fz" {
		return fmt.Errorf("fztune は fz ターゲット専用")
	}
	if err := mb86.FZSoCReplay(w); err != nil {
		return fmt.Errorf("SoC 初期化表の再生: %w", err)
	}
	reg03, err := mb86.FZTunerInit(w)
	if err != nil {
		return fmt.Errorf("フロントエンド初期化: %w", err)
	}
	fmt.Printf("フロントエンド初期化をした (復調器レジスタ 0x03 = 0x%02x)\n", reg03)
	freq, div := mb86.FZPLLDivider(*ch)
	locked, raw, err := mb86.FZTune(w, *ch)
	if err != nil {
		return fmt.Errorf("選局: %w", err)
	}
	fmt.Printf("ch%d (周波数 %d kHz、PLL 分周 %d): ロック %v、信号強度の生値 %d\n",
		*ch, freq, div, locked, raw)
	return nil
}

// cmdFZCapTest は SoC 初期化 → 選局 → 取り込み設定 → 開始まで
// 行い、書き込み位置が進むかを報告する。
func cmdFZCapTest(args []string) error {
	fs := flag.NewFlagSet("fzcaptest", flag.ExitOnError)
	c := addCommon(fs)
	var chVal int
	fs.IntVar(&chVal, "channel", 27, "UHF チャンネル")
	fs.IntVar(&chVal, "ch", 27, "同上 (--channel の旧名)")
	ch := &chVal
	fs.Parse(args)

	t, w, closeFn, err := openFresh(c)
	if err != nil {
		return err
	}
	defer closeFn()
	if t.Name() != "fz" {
		return fmt.Errorf("fzcaptest は fz ターゲット専用")
	}
	if err := mb86.FZSoCReplay(w); err != nil {
		return fmt.Errorf("SoC 初期化表の再生: %w", err)
	}
	if _, err := mb86.FZTunerInit(w); err != nil {
		return fmt.Errorf("フロントエンド初期化: %w", err)
	}
	locked, _, err := mb86.FZTune(w, *ch)
	if err != nil {
		return fmt.Errorf("選局: %w", err)
	}
	fmt.Printf("選局 ch%d: ロック %v\n", *ch, locked)
	if err := mb86.FZCapStart(w); err != nil {
		return fmt.Errorf("取り込み設定: %w", err)
	}
	fmt.Println("取り込み設定をした (書き込み保持を確認)")
	defer mb86.FZCapStop(w)
	if err := mb86.FZCapRun(w); err != nil {
		return fmt.Errorf("取り込み開始: %w", err)
	}
	for i := 0; i < 6; i++ {
		time.Sleep(500 * time.Millisecond)
		wptr, err := mb86.FZCapWptr(w)
		if err != nil {
			return fmt.Errorf("書き込み位置の読み: %w", err)
		}
		fmt.Printf("書き込み位置: 0x%05x\n", wptr)
	}
	// リング先頭 (窓アドレス 0x38EC00) を直接読んで、
	// タイムスタンプ + TS らしい並びかを見る
	ring, err := w.Read(0x38EC00, 192*2)
	if err != nil {
		return fmt.Errorf("リングの直接読み: %w", err)
	}
	fmt.Printf("リング先頭: % x\n", ring[:16])
	fmt.Printf("単位の先頭 +4 のバイト: 0x%02x (TS 同期なら 0x47)\n", ring[4])
	fmt.Printf("次の単位 +4 のバイト: 0x%02x\n", ring[192+4])
	return nil
}

// recordFZ は FZ 系の実 TS 取得 (record の fz 振り分け先):
// SoC 初期化表の再生 → フロントエンド初期化と選局 → 取り込み
// 設定 → body 導入 → bulk 受信を始めてからライタ開始 →
// 書き込み位置を見ながら PUMP を繰り返し、192 バイト単位から
// TS を取り出す。機器は開いた状態で呼ばれる。
func recordFZ(t mb86.Target, w *mb86.Window, ch, seconds int, out, rawOut string) error {
	orig, err := mb86.SaveOriginals(t, w)
	if err != nil {
		return err
	}
	if err := mb86.FZSoCReplay(w); err != nil {
		return fmt.Errorf("SoC 初期化表の再生: %w", err)
	}
	if _, err := mb86.FZTunerInit(w); err != nil {
		return fmt.Errorf("フロントエンド初期化: %w", err)
	}
	locked, raw, err := mb86.FZTune(w, ch)
	if err != nil {
		return fmt.Errorf("選局: %w", err)
	}
	fmt.Fprintf(os.Stderr, "選局した: ch%d、ロック %v、信号強度の生値 %d\n", ch, locked, raw)
	if !locked {
		return fmt.Errorf("ロックしなかった (アンテナやチャンネルを確認)")
	}
	time.Sleep(500 * time.Millisecond)

	cleanup := func() {
		_ = mb86.FZCapStop(w)
		if err := mb86.Restore(t, w, orig); err != nil {
			fmt.Fprintln(os.Stderr, "警告: 復元に失敗した。挿し直しが必要:", err)
		} else {
			fmt.Fprintln(os.Stderr, "原状へ復元した")
		}
	}
	if err := mb86.FZCapStart(w); err != nil {
		return fmt.Errorf("取り込み設定: %w", err)
	}
	if err := mb86.InstallBody(t, w); err != nil {
		cleanup()
		return fmt.Errorf("body の書き込み: %w", err)
	}
	if err := t.InstallHook(w); err != nil {
		cleanup()
		return fmt.Errorf("フックの書き込み: %w", err)
	}
	fmt.Fprintln(os.Stderr, "フックを差した")

	chunks, stopStream, err := w.StartBulkIn(0x81, 16, 8192, 128)
	if err != nil {
		cleanup()
		return fmt.Errorf("bulk 受信の開始: %w", err)
	}
	var rawBuf []byte
	done := make(chan struct{})
	go func() {
		defer close(done)
		for chunk := range chunks {
			rawBuf = append(rawBuf, chunk...)
		}
	}()
	if err := mb86.FZCapRun(w); err != nil {
		stopStream()
		<-done
		cleanup()
		return fmt.Errorf("取り込み開始: %w", err)
	}
	fmt.Fprintln(os.Stderr, "取り込みを開始した")

	var ringPos uint32
	var rptr uint32
	seq := uint32(1)
	pumpErrs := 0
	deadline := recordDeadline(seconds)
	for recordActive(deadline) {
		wptr, err := mb86.FZCapWptr(w)
		if err != nil {
			pumpErrs++
			if pumpErrs >= 5 {
				stopStream()
				<-done
				cleanup()
				return fmt.Errorf("書き込み位置の読み: %w", err)
			}
			time.Sleep(5 * time.Millisecond)
			continue
		}
		avail := (wptr + mb86.RingSize - ringPos) % mb86.RingSize
		packets := avail / 512 / 16 * 16
		if packets == 0 {
			time.Sleep(1 * time.Millisecond)
			continue
		}
		if packets > 128 {
			packets = 128
		}
		seq++
		pkt := mb86.BuildPacket(t, seq, mb86.OpPump, packets, 0x200000)
		binary.BigEndian.PutUint32(pkt[20:], 0x8138EC00+ringPos)
		resp, err := t.Exchange(w, pkt)
		if err != nil {
			pumpErrs++
			if pumpErrs >= 5 {
				stopStream()
				<-done
				cleanup()
				return fmt.Errorf("PUMP の交換: %w", err)
			}
			continue
		}
		if st := mb86.PacketWord(resp, 8); st != mb86.StatusOK || mb86.PacketWord(resp, 12) != packets {
			pumpErrs++
			if pumpErrs >= 5 {
				stopStream()
				<-done
				cleanup()
				return fmt.Errorf("PUMP が失敗 (状態 %d、送出 %d / %d)", st, mb86.PacketWord(resp, 12), packets)
			}
			continue
		}
		pumpErrs = 0
		ringPos = (ringPos + packets*512) % mb86.RingSize
		if floor := ringPos / mb86.RingUnit * mb86.RingUnit; floor != rptr {
			if err := mb86.FZCapSetRptr(w, floor); err == nil {
				rptr = floor
			}
		}
	}
	_ = mb86.FZCapStop(w)
	stopStream()
	<-done
	fmt.Fprintf(os.Stderr, "bulk IN 0x81: %d バイト受けた\n", len(rawBuf))
	if rawOut != "" {
		if err := os.WriteFile(rawOut, rawBuf, 0o644); err != nil {
			fmt.Fprintln(os.Stderr, "警告: raw の書き出しに失敗:", err)
		}
	}
	ts, st := rects.StripUnits(rawBuf)
	rects.CheckTS(ts, &st)
	if err := writeTSOut(out, ts); err != nil {
		cleanup()
		return fmt.Errorf("TS の書き出し: %w", err)
	}
	fmt.Fprintf(os.Stderr, "TS: %d 単位 → %d パケット (%d バイト)、読み飛ばし %d バイト、TEI %d、連続性の飛び %d、重複 %d\n",
		st.Units, st.Packets, len(ts), st.Skipped, st.TEI, st.Continuity, st.Duplicates)
	fmt.Fprintf(os.Stderr, "書き出し: %s\n", out)
	cleanup()
	return nil
}

// recordXZ は XZ 系の実 TS 取得 (record の xz 振り分け先):
// SoC 初期化表 (9 件) の再生 → 前面の初期化と選局 → 取り込み
// 設定 → body 導入 (郵便受け方式) → bulk 受信を始めてから
// ライタ開始 → 書き込み位置を見ながら PUMP を繰り返す。
// 取り込みブロックとリングは FZ と同じ (MB8AC018 共通) ため、
// FZCap 系の関数をそのまま使う。機器は開いた状態で呼ばれる。
func recordXZ(t mb86.Target, w *mb86.Window, ch, seconds int, out, rawOut string) error {
	orig, err := mb86.SaveOriginals(t, w)
	if err != nil {
		return err
	}
	if err := mb86.XZSoCReplay(w); err != nil {
		return fmt.Errorf("SoC 初期化表の再生: %w", err)
	}
	if err := mb86.XZFEInit(w); err != nil {
		return fmt.Errorf("フロントエンド初期化: %w", err)
	}
	if err := mb86.XZTune(w, ch); err != nil {
		return fmt.Errorf("選局: %w", err)
	}
	locked := false
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); {
		ok, err := mb86.XZFELocked(w)
		if err != nil {
			return fmt.Errorf("ロック判定: %w", err)
		}
		if ok {
			locked = true
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	if !locked {
		return fmt.Errorf("10 秒以内にロックしなかった (アンテナやチャンネルを確認)")
	}
	if cnr, err := mb86.XZFECNRaw(w); err == nil {
		fmt.Fprintf(os.Stderr, "選局した: ch%d、ロックした (C/N の生値 %d)\n", ch, cnr)
	} else {
		fmt.Fprintf(os.Stderr, "選局した: ch%d、ロックした\n", ch)
	}
	time.Sleep(500 * time.Millisecond)

	cleanup := func() {
		_ = mb86.FZCapStop(w)
		if err := mb86.Restore(t, w, orig); err != nil {
			fmt.Fprintln(os.Stderr, "警告: 復元に失敗した。挿し直しが必要:", err)
		} else {
			fmt.Fprintln(os.Stderr, "原状へ復元した")
		}
	}
	if err := mb86.FZCapStart(w); err != nil {
		return fmt.Errorf("取り込み設定: %w", err)
	}
	if err := mb86.InstallBody(t, w); err != nil {
		cleanup()
		return fmt.Errorf("body の書き込み: %w", err)
	}
	if err := t.InstallHook(w); err != nil {
		cleanup()
		return fmt.Errorf("フックの書き込み: %w", err)
	}
	fmt.Fprintln(os.Stderr, "フックを差した")

	chunks, stopStream, err := w.StartBulkIn(0x81, 16, 8192, 128)
	if err != nil {
		cleanup()
		return fmt.Errorf("bulk 受信の開始: %w", err)
	}
	var rawBuf []byte
	done := make(chan struct{})
	go func() {
		defer close(done)
		for chunk := range chunks {
			rawBuf = append(rawBuf, chunk...)
		}
	}()
	if err := mb86.FZCapRun(w); err != nil {
		stopStream()
		<-done
		cleanup()
		return fmt.Errorf("取り込み開始: %w", err)
	}
	fmt.Fprintln(os.Stderr, "取り込みを開始した")

	var ringPos uint32
	var rptr uint32
	seq := uint32(1)
	pumpErrs := 0
	deadline := recordDeadline(seconds)
	for recordActive(deadline) {
		wptr, err := mb86.FZCapWptr(w)
		if err != nil {
			pumpErrs++
			if pumpErrs >= 5 {
				stopStream()
				<-done
				cleanup()
				return fmt.Errorf("書き込み位置の読み: %w", err)
			}
			time.Sleep(5 * time.Millisecond)
			continue
		}
		avail := (wptr + mb86.RingSize - ringPos) % mb86.RingSize
		packets := avail / 512 / 16 * 16
		if packets == 0 {
			time.Sleep(1 * time.Millisecond)
			continue
		}
		if packets > 128 {
			packets = 128
		}
		seq++
		pkt := mb86.BuildPacket(t, seq, mb86.OpPump, packets, 0x200000)
		binary.BigEndian.PutUint32(pkt[20:], 0x8138EC00+ringPos)
		resp, err := t.Exchange(w, pkt)
		if err != nil {
			pumpErrs++
			if pumpErrs >= 5 {
				stopStream()
				<-done
				cleanup()
				return fmt.Errorf("PUMP の交換: %w", err)
			}
			continue
		}
		if st := mb86.PacketWord(resp, 8); st != mb86.StatusOK || mb86.PacketWord(resp, 12) != packets {
			pumpErrs++
			if pumpErrs >= 5 {
				stopStream()
				<-done
				cleanup()
				return fmt.Errorf("PUMP が失敗 (状態 %d、送出 %d / %d)", st, mb86.PacketWord(resp, 12), packets)
			}
			continue
		}
		pumpErrs = 0
		ringPos = (ringPos + packets*512) % mb86.RingSize
		if floor := ringPos / mb86.RingUnit * mb86.RingUnit; floor != rptr {
			if err := mb86.FZCapSetRptr(w, floor); err == nil {
				rptr = floor
			}
		}
	}
	_ = mb86.FZCapStop(w)
	stopStream()
	<-done
	fmt.Fprintf(os.Stderr, "bulk IN 0x81: %d バイト受けた\n", len(rawBuf))
	if rawOut != "" {
		if err := os.WriteFile(rawOut, rawBuf, 0o644); err != nil {
			fmt.Fprintln(os.Stderr, "警告: raw の書き出しに失敗:", err)
		}
	}
	ts, st := rects.StripUnits(rawBuf)
	rects.CheckTS(ts, &st)
	if err := writeTSOut(out, ts); err != nil {
		cleanup()
		return fmt.Errorf("TS の書き出し: %w", err)
	}
	fmt.Fprintf(os.Stderr, "TS: %d 単位 → %d パケット (%d バイト)、読み飛ばし %d バイト、TEI %d、連続性の飛び %d、重複 %d\n",
		st.Units, st.Packets, len(ts), st.Skipped, st.TEI, st.Continuity, st.Duplicates)
	fmt.Fprintf(os.Stderr, "書き出し: %s\n", out)
	cleanup()
	return nil
}

// cmdFZScan は FZ の SoC 初期化 (クロックゲート + I2C 準備) の
// あと、I2C バスを走査して ACK のあるアドレスを探す調査コマンド。
// あわせて取り込みブロックの書き込み保持も確かめる。
func cmdFZScan(args []string) error {
	fs := flag.NewFlagSet("fzscan", flag.ExitOnError)
	c := addCommon(fs)
	fs.Parse(args)

	t, w, closeFn, err := openFresh(c)
	if err != nil {
		return err
	}
	defer closeFn()
	if t.Name() != "fz" {
		return fmt.Errorf("fzscan は fz ターゲット専用")
	}
	if err := mb86.FZSetGPIO(w); err != nil {
		return fmt.Errorf("GPIO 設定: %w", err)
	}
	if err := mb86.FZSoCInit(w); err != nil {
		return fmt.Errorf("SoC 初期化: %w", err)
	}
	fmt.Println("SoC 初期化をした (クロックゲート全開、I2C 準備)")

	// 取り込みブロックの書き込み保持 (ゲートが開いているか)
	if err := w.WriteU32BE(0xD01044, 0x00BC0000); err != nil {
		return fmt.Errorf("取り込みブロックへの書き: %w", err)
	}
	back, err := w.ReadU32BE(0xD01044)
	if err != nil {
		return fmt.Errorf("取り込みブロックの読み: %w", err)
	}
	fmt.Printf("取り込みブロック 0xD01044: 0x%08x を書いて読み戻し 0x%08x (保持 %v)\n",
		0x00BC0000, back, back == 0x00BC0000)

	found, err := mb86.FZI2CScan(w)
	if err != nil {
		return fmt.Errorf("I2C 走査: %w", err)
	}
	fmt.Printf("I2C で ACK があったアドレス: % x\n", found)
	for _, addr := range found {
		if v, err := mb86.FZI2CBusTransfer(w, addr, []byte{0x80}, 1); err == nil {
			fmt.Printf("  0x%02x: レジスタ 0x80 → 0x%02x\n", addr, v[0])
		}
	}
	return nil
}

// cmdDTScan は DT295 系の BoardOpen (チップ側設定 + I2C 準備) の
// あと、I2C バスを走査して ACK のあるアドレスを探す調査コマンド。
// フロントエンド構成が DT295 と違う機種 (GV-MVP/AZ 等) の切り分け用。
func cmdDTScan(args []string) error {
	fs := flag.NewFlagSet("dtscan", flag.ExitOnError)
	c := addCommon(fs)
	fs.Parse(args)

	t, w, closeFn, err := openFresh(c)
	if err != nil {
		return err
	}
	defer closeFn()
	if t.Name() != "dt295" {
		return fmt.Errorf("dtscan は dt295 ターゲット専用")
	}
	if err := mb86.BoardOpen(w); err != nil {
		return fmt.Errorf("BoardOpen: %w", err)
	}
	fmt.Println("BoardOpen をした (チップ側設定、I2C 準備)")
	found, err := mb86.I2CScan(w)
	if err != nil {
		return fmt.Errorf("I2C 走査: %w", err)
	}
	fmt.Printf("I2C で ACK があったアドレス: % x\n", found)
	return nil
}

// cmdFZFE は FZ 系フロントエンドの確認: GPIO 設定 → チューナー
// 初期化 → 選局 → ロック判定と信号強度の読みまで (取り込みはしない)。
func cmdFZFE(args []string) error {
	fs := flag.NewFlagSet("fzfe", flag.ExitOnError)
	c := addCommon(fs)
	var chVal int
	fs.IntVar(&chVal, "channel", 27, "UHF 物理チャンネル (13–52)")
	fs.IntVar(&chVal, "ch", 27, "同上 (--channel の旧名)")
	ch := &chVal
	fs.Parse(args)

	t, w, closeFn, err := openFresh(c)
	if err != nil {
		return err
	}
	defer closeFn()
	if t.Name() != "fz" {
		return fmt.Errorf("fzfe は fz ターゲット専用")
	}
	if err := mb86.FZSetGPIO(w); err != nil {
		return fmt.Errorf("GPIO 設定: %w", err)
	}
	reg03, err := mb86.FZTunerInit(w)
	if err != nil {
		return fmt.Errorf("チューナー初期化: %w", err)
	}
	fmt.Printf("チューナー初期化をした (復調器レジスタ 0x03 = 0x%02x)\n", reg03)
	locked, raw, err := mb86.FZTune(w, *ch)
	if err != nil {
		return fmt.Errorf("選局: %w", err)
	}
	fmt.Printf("選局した: ch%d、ロック %v、信号強度の生値 %d\n", *ch, locked, raw)
	if !locked {
		return fmt.Errorf("ロックしなかった (アンテナやチャンネルを確認)")
	}
	return nil
}

// cmdRecord は実 TS の取得 (DT295 系のみ): フロントエンドの
// 初期化と選局 → 取り込みブロックの設定 → body 導入 → bulk 受信を
// 始めてからライタ開始 → 書き込み位置を見ながら PUMP を繰り返し、
// 192 バイト単位の列からタイムスタンプを落として TS ファイルへ
// recordStop は --duration 0 (Ctrl-C まで) のときに信号で立てる。
var recordStop atomic.Bool

// recordDeadline は受信の締め切りを返す。duration が 0 以下なら
// ゼロ値 (締め切りなし) で、recordActive は信号が来るまで真。
func recordDeadline(duration int) time.Time {
	if duration <= 0 {
		return time.Time{}
	}
	return time.Now().Add(time.Duration(duration) * time.Second)
}

func recordActive(deadline time.Time) bool {
	if recordStop.Load() {
		return false
	}
	if deadline.IsZero() {
		return true
	}
	return time.Now().Before(deadline)
}

// writeTSOut は TS を out へ書く。"-" なら標準出力。
func writeTSOut(out string, ts []byte) error {
	if out == "-" {
		_, err := os.Stdout.Write(ts)
		return err
	}
	return os.WriteFile(out, ts, 0o644)
}

// 書く。終了時は逆順に止めて原状へ戻す。
func cmdRecord(args []string) error {
	fs := flag.NewFlagSet("record", flag.ExitOnError)
	c := addCommon(fs)
	var chVal int
	fs.IntVar(&chVal, "channel", 27, "UHF 物理チャンネル (13–52)")
	fs.IntVar(&chVal, "ch", 27, "同上 (--channel の旧名)")
	ch := &chVal
	freqKHz := fs.Int("freq-khz", 0, "周波数の直接指定 (kHz、--channel より優先)")
	var durVal int
	fs.IntVar(&durVal, "duration", 10, "受信する秒数 (0 なら Ctrl-C まで)")
	fs.IntVar(&durVal, "seconds", 10, "同上 (--duration の旧名)")
	seconds := &durVal
	outPath := fs.String("out", "-", "TS の出力ファイル (\" -\" は標準出力)")
	rawPath := fs.String("raw-out", "", "単位切り分け前のバイト列の出力ファイル (任意)")
	fs.Parse(args)

	freq := uint32(*freqKHz)
	if freq == 0 {
		f, err := isdbt.UHFChannelFreqKHz(*ch)
		if err != nil {
			return err
		}
		freq = f
	}
	out := *outPath

	if *seconds == 0 {
		sig := make(chan os.Signal, 1)
		signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
		defer signal.Stop(sig)
		go func() {
			<-sig
			recordStop.Store(true)
		}()
	}

	t, w, closeFn, err := openFresh(c)
	if err != nil {
		return err
	}
	defer closeFn()
	if t.Name() == "fz" {
		if *freqKHz != 0 {
			return fmt.Errorf("fz では --freq-khz は使えない (--channel で指定する)")
		}
		return recordFZ(t, w, *ch, *seconds, out, *rawPath)
	}
	if t.Name() == "xz" {
		if *freqKHz != 0 {
			return fmt.Errorf("xz では --freq-khz は使えない (--channel で指定する)")
		}
		return recordXZ(t, w, *ch, *seconds, out, *rawPath)
	}
	if t.Name() == "torne" {
		if *freqKHz != 0 {
			return fmt.Errorf("torne では --freq-khz は使えない (--channel で指定する)")
		}
		return recordTorne(t, w, *ch, *seconds, out, *rawPath)
	}
	if t.Name() != "dt295" {
		return fmt.Errorf("record は fz / dt295 / xz / torne ターゲット専用")
	}
	orig, err := mb86.SaveOriginals(t, w)
	if err != nil {
		return err
	}

	if err := mb86.BoardOpen(w); err != nil {
		return fmt.Errorf("チップ側の設定: %w", err)
	}
	if err := mb86.FEInit(w); err != nil {
		return fmt.Errorf("フロントエンド初期化: %w", err)
	}
	if err := mb86.FETune(w, freq); err != nil {
		return fmt.Errorf("選局 (%d kHz): %w", freq, err)
	}
	fmt.Fprintf(os.Stderr, "選局した: %d kHz (ch%d)\n", freq, *ch)
	locked := false
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); {
		ok, err := mb86.FELocked(w)
		if err != nil {
			return fmt.Errorf("ロック判定: %w", err)
		}
		if ok {
			locked = true
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	if !locked {
		return fmt.Errorf("10 秒以内にロックしなかった (アンテナやチャンネルを確認)")
	}
	if cnr, err := mb86.FECNRaw(w); err == nil {
		fmt.Fprintf(os.Stderr, "ロックした (C/N 生値 %d、小さいほど良い)\n", cnr)
	} else {
		fmt.Fprintln(os.Stderr, "ロックした")
	}
	// ロックから少し置いてから取り込みを始める
	time.Sleep(500 * time.Millisecond)

	cleanup := func() {
		_ = mb86.CapStop(w)
		if err := mb86.Restore(t, w, orig); err != nil {
			fmt.Fprintln(os.Stderr, "警告: 復元に失敗した。挿し直しが必要:", err)
		} else {
			fmt.Fprintln(os.Stderr, "原状へ復元した")
		}
		_ = mb86.WindowRestoreBase(w)
	}

	if err := mb86.CapStart(w); err != nil {
		_ = mb86.WindowRestoreBase(w)
		return fmt.Errorf("取り込み設定: %w", err)
	}
	if err := mb86.InstallBody(t, w); err != nil {
		cleanup()
		return fmt.Errorf("body の書き込み: %w", err)
	}
	if err := t.InstallHook(w); err != nil {
		cleanup()
		return fmt.Errorf("フックの書き込み: %w", err)
	}
	fmt.Fprintln(os.Stderr, "フックを差した")

	chunks, stopStream, err := w.StartBulkIn(0x81, 16, 8192, 128)
	if err != nil {
		cleanup()
		return fmt.Errorf("bulk 受信の開始: %w", err)
	}
	var raw []byte
	done := make(chan struct{})
	go func() {
		defer close(done)
		for chunk := range chunks {
			raw = append(raw, chunk...)
		}
	}()

	if err := mb86.CapRun(w); err != nil {
		stopStream()
		<-done
		cleanup()
		return fmt.Errorf("ライタ開始: %w", err)
	}
	fmt.Fprintln(os.Stderr, "取り込みを開始した")

	var ringPos uint32
	var rptr uint32
	seq := uint32(1)
	pumpErrs := 0
	deadline := recordDeadline(*seconds)
	for recordActive(deadline) {
		wptr, err := mb86.CapWptr(w)
		if err != nil {
			pumpErrs++
			if pumpErrs >= 5 {
				stopStream()
				<-done
				cleanup()
				return fmt.Errorf("書き込み位置の読み: %w", err)
			}
			time.Sleep(5 * time.Millisecond)
			continue
		}
		avail := (wptr + mb86.RingSize - ringPos) % mb86.RingSize
		packets := avail / 512 / 16 * 16
		if packets == 0 {
			time.Sleep(1 * time.Millisecond)
			continue
		}
		if packets > 128 {
			packets = 128
		}
		seq++
		pkt := mb86.BuildPacket(t, seq, mb86.OpPump, packets, 0x200000)
		binary.BigEndian.PutUint32(pkt[20:], 0x8138EC00+ringPos)
		resp, err := t.Exchange(w, pkt)
		if err != nil {
			pumpErrs++
			if pumpErrs >= 5 {
				stopStream()
				<-done
				cleanup()
				return fmt.Errorf("PUMP の交換: %w", err)
			}
			continue
		}
		if st := mb86.PacketWord(resp, 8); st != mb86.StatusOK || mb86.PacketWord(resp, 12) != packets {
			pumpErrs++
			if pumpErrs >= 5 {
				stopStream()
				<-done
				cleanup()
				return fmt.Errorf("PUMP が失敗 (状態 %d、送出 %d / %d)", st, mb86.PacketWord(resp, 12), packets)
			}
			continue
		}
		pumpErrs = 0
		ringPos = (ringPos + packets*512) % mb86.RingSize
		if floor := ringPos / mb86.RingUnit * mb86.RingUnit; floor != rptr {
			if err := mb86.CapSetRptr(w, floor); err == nil {
				rptr = floor
			}
		}
	}
	_ = mb86.CapStop(w)
	stopStream()
	<-done
	fmt.Fprintf(os.Stderr, "bulk IN 0x81: %d バイト受けた\n", len(raw))

	if *rawPath != "" {
		if err := os.WriteFile(*rawPath, raw, 0o644); err != nil {
			fmt.Fprintln(os.Stderr, "警告: raw の書き出しに失敗:", err)
		}
	}
	ts, st := rects.StripUnits(raw)
	rects.CheckTS(ts, &st)
	if err := writeTSOut(out, ts); err != nil {
		cleanup()
		return fmt.Errorf("TS の書き出し: %w", err)
	}
	fmt.Fprintf(os.Stderr, "TS: %d 単位 → %d パケット (%d バイト)、読み飛ばし %d バイト、TEI %d、連続性の飛び %d、重複 %d\n",
		st.Units, st.Packets, len(ts), st.Skipped, st.TEI, st.Continuity, st.Duplicates)
	fmt.Fprintf(os.Stderr, "書き出し: %s\n", out)
	cleanup()
	return nil
}

// recordTorne は torne (CECH-ZD1) の実 TS 取得: クロック →
// I2C 初期化 → 復調器リセット → DiB 初期化と選局 → 取り込み
// 設定 → body 導入 → bulk 受信を始めてからライタ開始 →
// 書き込み位置を見ながら PUMP を繰り返す。機器は開いた状態で
// 呼ばれる。
func recordTorne(t mb86.Target, w *mb86.Window, ch, seconds int, out, rawOut string) error {
	orig, err := mb86.SaveOriginals(t, w)
	if err != nil {
		return err
	}
	if err := mb86.TorneClocks(w); err != nil {
		return fmt.Errorf("クロック設定: %w", err)
	}
	if err := mb86.TorneI2CInit(w); err != nil {
		return fmt.Errorf("I2C 初期化: %w", err)
	}
	if err := mb86.TorneResetDemod(w); err != nil {
		return fmt.Errorf("復調器リセット: %w", err)
	}
	d, err := mb86.TorneDibInit(w)
	if err != nil {
		return fmt.Errorf("DiB 初期化: %w", err)
	}
	freqHz := uint32(473143+(ch-13)*6000) * 1000
	locked, err := mb86.TorneDibTune(d, freqHz)
	if err != nil {
		return fmt.Errorf("選局: %w", err)
	}
	st, err := mb86.TorneDibReadStatus(d)
	if err != nil {
		return fmt.Errorf("状態読み: %w", err)
	}
	fmt.Fprintf(os.Stderr, "選局した: ch%d、ロック %v、C/N %.2f dB、強度 %.1f dBm\n",
		ch, locked, float64(st.CnrX100)/100, float64(st.StrengthDbmX1000)/1000)
	if !locked {
		return fmt.Errorf("ロックしなかった (アンテナやチャンネルを確認)")
	}
	time.Sleep(500 * time.Millisecond)

	cleanup := func() {
		_ = mb86.TorneCapStop(w)
		if err := mb86.Restore(t, w, orig); err != nil {
			fmt.Fprintln(os.Stderr, "警告: 復元に失敗した。挿し直しが必要:", err)
		} else {
			fmt.Fprintln(os.Stderr, "原状へ復元した")
		}
	}
	if err := mb86.TorneCapStart(w); err != nil {
		return fmt.Errorf("取り込み設定: %w", err)
	}
	if err := mb86.InstallBody(t, w); err != nil {
		cleanup()
		return fmt.Errorf("body の書き込み: %w", err)
	}
	if err := t.InstallHook(w); err != nil {
		cleanup()
		return fmt.Errorf("フックの書き込み: %w", err)
	}
	fmt.Fprintln(os.Stderr, "フックを差した")

	chunks, stopStream, err := w.StartBulkIn(0x81, 16, 8192, 128)
	if err != nil {
		cleanup()
		return fmt.Errorf("bulk 受信の開始: %w", err)
	}
	var rawBuf []byte
	done := make(chan struct{})
	go func() {
		defer close(done)
		for chunk := range chunks {
			rawBuf = append(rawBuf, chunk...)
		}
	}()
	if err := mb86.TorneCapRun(w); err != nil {
		stopStream()
		<-done
		cleanup()
		return fmt.Errorf("取り込み開始: %w", err)
	}
	fmt.Fprintln(os.Stderr, "取り込みを開始した")

	var ringPos uint32
	var rptr uint32
	seq := uint32(1)
	pumpErrs := 0
	deadline := recordDeadline(seconds)
	for recordActive(deadline) {
		wptr, err := mb86.TorneCapWptr(w)
		if err != nil {
			pumpErrs++
			if pumpErrs >= 5 {
				stopStream()
				<-done
				cleanup()
				return fmt.Errorf("書き込み位置の読み: %w", err)
			}
			time.Sleep(5 * time.Millisecond)
			continue
		}
		avail := (wptr + mb86.TorneRingSizeB - ringPos) % mb86.TorneRingSizeB
		packets := avail / 512 / 16 * 16
		if packets == 0 {
			time.Sleep(1 * time.Millisecond)
			continue
		}
		if packets > 128 {
			packets = 128
		}
		seq++
		pkt := mb86.BuildPacket(t, seq, mb86.OpPump, packets, 0x200000)
		binary.BigEndian.PutUint32(pkt[20:], mb86.TorneRingBaseCPU+ringPos)
		resp, err := t.Exchange(w, pkt)
		if err != nil {
			pumpErrs++
			if pumpErrs >= 5 {
				stopStream()
				<-done
				cleanup()
				return fmt.Errorf("PUMP の交換: %w", err)
			}
			continue
		}
		if st := mb86.PacketWord(resp, 8); st != mb86.StatusOK || mb86.PacketWord(resp, 12) != packets {
			pumpErrs++
			if pumpErrs >= 5 {
				stopStream()
				<-done
				cleanup()
				return fmt.Errorf("PUMP が失敗 (状態 %d、送出 %d / %d)", st, mb86.PacketWord(resp, 12), packets)
			}
			continue
		}
		pumpErrs = 0
		ringPos = (ringPos + packets*512) % mb86.TorneRingSizeB
		if floor := ringPos / mb86.RingUnit * mb86.RingUnit; floor != rptr {
			if err := mb86.TorneCapSetRptr(w, floor); err == nil {
				rptr = floor
			}
		}
	}
	_ = mb86.TorneCapStop(w)
	stopStream()
	<-done
	fmt.Fprintf(os.Stderr, "bulk IN 0x81: %d バイト受けた\n", len(rawBuf))
	if rawOut != "" {
		if err := os.WriteFile(rawOut, rawBuf, 0o644); err != nil {
			fmt.Fprintln(os.Stderr, "警告: raw の書き出しに失敗:", err)
		}
	}
	ts, tsStats := rects.StripUnits(rawBuf)
	rects.CheckTS(ts, &tsStats)
	if err := writeTSOut(out, ts); err != nil {
		cleanup()
		return fmt.Errorf("TS の書き出し: %w", err)
	}
	fmt.Fprintf(os.Stderr, "TS: %d 単位 → %d パケット (%d バイト)、読み飛ばし %d バイト、TEI %d、連続性の飛び %d、重複 %d\n",
		tsStats.Units, tsStats.Packets, len(ts), tsStats.Skipped, tsStats.TEI, tsStats.Continuity, tsStats.Duplicates)
	fmt.Fprintf(os.Stderr, "書き出し: %s\n", out)
	cleanup()
	return nil
}

var _ = usbdev.ID{}
