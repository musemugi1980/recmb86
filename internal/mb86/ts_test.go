// SPDX-License-Identifier: MIT
// Copyright (c) 2026 musemugi1980

package mb86

import (
	"bytes"
	"testing"
)

// makeUnit はタイムスタンプ付き 192 バイト単位 1 つを作る。
func makeUnit(pid uint16, cc int, tei bool) []byte {
	unit := make([]byte, RingUnit)
	pkt := unit[4:]
	pkt[0] = 0x47
	pkt[1] = byte(pid >> 8)
	if tei {
		pkt[1] |= 0x80
	}
	pkt[2] = byte(pid)
	pkt[3] = 0x10 | byte(cc&0x0F)
	return unit
}

func TestStripAndCheckTS(t *testing.T) {
	var raw []byte
	for i := 0; i < 4; i++ {
		raw = append(raw, makeUnit(0x100, i, false)...)
	}
	raw = append(raw, makeUnit(0x100, 6, true)...) // CC が 4 → 6 へ飛ぶ + TEI
	ts, st := StripUnits(raw)
	if len(ts) != 5*188 {
		t.Fatalf("TS %d バイト", len(ts))
	}
	CheckTS(ts, &st)
	if st.Units != 5 || st.Skipped != 0 {
		t.Fatalf("単位 %d 読み飛ばし %d", st.Units, st.Skipped)
	}
	if st.Packets != 5 || st.TEI != 1 || st.Continuity != 1 {
		t.Fatalf("パケット %d TEI %d 連続性 %d", st.Packets, st.TEI, st.Continuity)
	}
	// 同期バイトが違う単位は捨てられる
	bad := makeUnit(0x100, 0, false)
	bad[4] = 0x00
	ts2, st2 := StripUnits(append(raw, bad...))
	if st2.Skipped != RingUnit || !bytes.Equal(ts2, ts) {
		t.Fatalf("同期不良の扱い: %+v", st2)
	}
	// 先頭に 4 バイトのずれがあっても位相を探して切り分ける
	shifted := append([]byte{0xFF, 0xFF, 0xFF, 0xFF}, raw...)
	ts3, st3 := StripUnits(shifted)
	if !bytes.Equal(ts3, ts) || st3.Skipped != 4 {
		t.Fatalf("ずれの扱い: %+v", st3)
	}
}

func TestUHFChannelFreq(t *testing.T) {
	f, err := UHFChannelFreqKHz(27)
	if err != nil || f != 557143 {
		t.Fatalf("ch27 = %d, %v", f, err)
	}
	if _, err := UHFChannelFreqKHz(12); err == nil {
		t.Fatal("ch12 は範囲外のはず")
	}
}
