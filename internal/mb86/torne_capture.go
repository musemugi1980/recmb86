// SPDX-License-Identifier: MIT
// Copyright (c) 2026 musemugi1980

package mb86

import "fmt"

// torne (CECH-ZD1) の取り込みブロック (0xD00000 台) と
// USB ストリームの開始列。px4_drv の torne_bridge.c の
// stream_setup のホスト側の書き込みに倣う。codec コア
// (core0) は使わない: リング (0xAE4000 から 0x600000
// バイト) への書き込みまでをエンジンに任せ、EP1 への送出は
// 機材内プログラムのポンプが担う。1 単位はタイムスタンプ
// 4 バイト + TS 188 バイト = 192 バイト (FZ / XZ と同じ)。

const (
	// TorneRingBaseBus はエンジンのライタへ書くバス側の
	// アドレス。CPU から読むときは TorneRingBaseCPU。
	TorneRingBaseBus = 0x00AE4000
	TorneRingBaseCPU = 0x80AE4000
	TorneRingSizeB   = 0x600000
)

var torneCapRelease = []fzRegWrite{
	{0xD000C4, 0}, {0xD00000, 0xFFFFFFFF}, {0xD00004, 0x001F33FF},
	{0xD00000, 0x30030FFF}, {0xD00000, 0x00030000}, {0xD00004, 0x00003305},
}

var torneCapConfig = []fzRegWrite{
	{0xD01040, 0}, {0xD01064, 0}, {0xD010A0, 0}, {0xD010A4, 0}, {0xD010A8, 0},
	{0xD01020, 0x02000000}, // 入力を保持
	{0xD01004, 0},
	{0xD01044, 0x00BC0000}, // 188 バイトパケット
	{0xD01048, 0x47000000}, // 同期バイト
	{0xD0104C, 0x00FFFFFF}, {0xD01050, 0}, {0xD01060, 0},
	{0xD01000, 0x06070000}, // ポートモード
	{0xD01080, 0x01000000}, // タイムスタンプ: 192 バイト単位
	{0xD01088, 0}, {0xD0108C, 0xFF}, {0xD01084, 0}, {0xD01090, 0x01000000},
	{0xD02028, 0}, {0xD0202C, 0}, {0xD02030, 0}, {0xD02038, 0},
	{0xD02000, 0x03020300}, {0xD02020, TorneRingBaseBus}, {0xD02024, TorneRingSizeB},
	{0xD00004, 0x00043305},
}

var torneCapRun = []fzRegWrite{
	{0xD02010, 0x04000000}, {0xD01040, 0}, {0xD01020, 0x02000000},
	{0xD02028, 0}, {0xD0202C, 0}, {0xD02030, 0}, {0xD02038, 0},
	{0xD01020, 0}, {0xD01040, 0x03000000}, // 入力開始
	{0xD010A4, 0x13170400},
	{0xD00484, 0x01000000}, // タイムスタンプクロック
	{0xD00488, 0x206C0000},
	{0xD02010, 0x02000000}, // ライタ開始
}

var torneCapStop = []fzRegWrite{
	{0xD02010, 0x04000000}, {0xD01040, 0}, {0xD01020, 0x02000000},
}

// TorneCapStart は取り込みブロックを設定する。書き込みが
// 保持されるか (ブロックの電源が入っているか) を確かめる。
func TorneCapStart(w *Window) error {
	if err := fzWriteList(w, torneCapRelease); err != nil {
		return err
	}
	if err := w.WriteU32BE(0xD01044, 0x00BC0000); err != nil {
		return err
	}
	back, err := w.ReadU32BE(0xD01044)
	if err != nil {
		return err
	}
	if back != 0x00BC0000 {
		return fmt.Errorf("取り込みブロックの書き込みが保持されない (読み戻し 0x%08x)", back)
	}
	return fzWriteList(w, torneCapConfig)
}

// TorneCapRun は USB 側のストリームブロックを有効化して
// から (torne_bridge の stream_setup の末尾)、入力とライタを
// 開始する (start_stream)。
func TorneCapRun(w *Window) error {
	if err := torneSet32(w, torneUSBEnable, 0xF0000); err != nil {
		return err
	}
	usbTail := []fzRegWrite{
		{0xFD8200, 1},          // DMA0 制御
		{0xFD8220, 1},          // DMA1 制御
		{0xFD8240, 0},          // DMA2 制御
		{0xFD82A0, 0},          // DMA5 制御
		{0xFD8200, 0},          // DMA0 制御
		{0xFD8204, 0xB09F0000}, // DMA0 設定
		{0xFD8200, 2},          // DMA0 制御
		{0xFD8220, 0},          // DMA1 制御
		{0xFD8224, 0xB09F2000}, // DMA1 設定
		{0xFD8220, 2},          // DMA1 制御
		{0xFD8300, 1},          // DMA8 制御 (EP 0x02 の受けは保持)
		{0xFD8304, 0x00008004}, // DMA8 設定
	}
	if err := torneClear32(w, torneUSBReset, 0xF0000); err != nil {
		return err
	}
	if err := fzWriteList(w, usbTail); err != nil {
		return err
	}
	// EP1 のリセット: 制御語へ 1 を立て、抜けるまで待って戻す
	if err := w.WriteU32BE(0xFDBD08, 0x00FF6001); err != nil {
		return err
	}
	for i := 0; i < 100; i++ {
		v, err := w.ReadU32BE(0xFDBD08)
		if err != nil {
			return err
		}
		if v&1 == 0 {
			break
		}
	}
	if err := w.WriteU32BE(0xFDBD08, 0x00FF6000); err != nil {
		return err
	}
	if err := w.WriteU32BE(0xFDBC14, 0x00060030); err != nil { // EP モード
		return err
	}
	return fzWriteList(w, torneCapRun)
}

// TorneCapStop はライタを止め、入力を閉じる。
func TorneCapStop(w *Window) error {
	return fzWriteList(w, torneCapStop)
}

// TorneCapWptr はリングの書き込み位置を返す。位置の
// レジスターは 0xD02038 (px4 の core0 プログラムが DMA の
// 追従に使うもの。0xD02028 は FZ / XZ の位置とは別物)。
func TorneCapWptr(w *Window) (uint32, error) {
	v, err := w.ReadU32BE(0xD02038)
	if err != nil {
		return 0, err
	}
	return v % TorneRingSizeB, nil
}

// TorneCapSetRptr はリングの読み出し位置を設定する
// (192 バイト単位)。
func TorneCapSetRptr(w *Window, rptr uint32) error {
	if rptr >= TorneRingSizeB || rptr%192 != 0 {
		return fmt.Errorf("読み出し位置が不正: 0x%x", rptr)
	}
	return w.WriteU32BE(0xD0202C, rptr)
}
