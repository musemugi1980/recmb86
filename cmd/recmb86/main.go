// SPDX-License-Identifier: MIT
// Copyright (c) 2026 musemugi1980

// recmb86 は MB86 系チューナーを boot0 直接操作方式で稼働させるための
// 検証用テストプログラム。機種ごとの差は internal/mb86 の Target
// プロファイルに閉じ込め、段階ごとの流れは共通化する:
//
//	probe    読み取りだけの確認 (チップ窓、STATE、領域照合)
//	stage    body を書いて読み戻し、復元する (書き込み可否の測定)
//	hooktest フック導入、通常読みと PING/PEEK の確認、復元
package main

import (
	"encoding/binary"
	"encoding/hex"
	"flag"
	"fmt"
	"os"
	"strconv"
	"time"

	"recmb86/internal/mb86"
	"recmb86/internal/usbdev"
	"recmb86/internal/usbfs"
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
	fmt.Fprintln(os.Stderr, "使い方: recmb86 <probe|stage|hooktest|card|pump> [オプション]")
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
		_ = mb86.CardPowerDown(w)
		return fmt.Errorf("ATR の読み: %w", err)
	}
	fmt.Printf("ATR (%d バイト): % x\n", len(atr), atr)
	if apdu != nil {
		resp, err := mb86.CardAPDU(w, atr, apdu)
		if err != nil {
			_ = mb86.CardPowerDown(w)
			return fmt.Errorf("APDU の往復: %w", err)
		}
		fmt.Printf("APDU 応答 (%d バイト): % x\n", len(resp), resp)
		if len(resp) >= 2 {
			fmt.Printf("SW: %02x %02x\n", resp[len(resp)-2], resp[len(resp)-1])
		}
	}
	if err := mb86.CardPowerDown(w); err != nil {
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

var _ = usbdev.ID{}
