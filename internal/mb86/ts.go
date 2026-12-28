// SPDX-License-Identifier: MIT
// Copyright (c) 2026 musemugi1980

package mb86

// リングから読んだバイト列 (192 バイト単位: タイムスタンプ 4 バイト
// + TS 188 バイト) の切り分けと、TS の健全性の集計。
// バイト列が単位の途中から始まることがあるため、切り分けは
// 同期バイトの位置で位相を探し直しながら行う (px4_drv の
// torne_framer と同じ考え方)。

// TSStats は TS の集計結果。
type TSStats struct {
	Units      int // 切り分けた 192 バイト単位の数
	Skipped    int // 位相探しで読み飛ばしたバイト数
	Packets    int // TS パケット数
	TEI        int // transport error indicator が立ったパケット
	Continuity int // 連続性カウンタの飛び (PID ごと)
	Duplicates int // 連続性カウンタが同じパケット (重複)
}

// resyncTS は from 以降で単位の先頭を探す: 単位先頭 + 4 の同期
// バイトと、次の単位の同期バイト (データが届く範囲で) が両方
// 0x47 になる位置。見つからなければ -1。
func resyncTS(data []byte, from int) int {
	for off := from; off+RingUnit <= len(data); off++ {
		if data[off+4] != 0x47 {
			continue
		}
		next := off + RingUnit + 4
		if next >= len(data) || data[next] == 0x47 {
			return off
		}
	}
	return -1
}

// StripUnits は 192 バイト単位の列からタイムスタンプを落として
// TS バイト列へ変換する。位相が合わない箇所は探し直して読み飛ばす。
func StripUnits(data []byte) ([]byte, TSStats) {
	var st TSStats
	var ts []byte
	offset := 0
	for offset+RingUnit <= len(data) {
		if data[offset+4] == 0x47 {
			ts = append(ts, data[offset+4:offset+4+188]...)
			st.Units++
			offset += RingUnit
			continue
		}
		next := resyncTS(data, offset+1)
		if next < 0 {
			st.Skipped += len(data) - offset
			break
		}
		st.Skipped += next - offset
		offset = next
	}
	return ts, st
}

// CheckTS は TS バイト列 (188 バイトの倍数) の TEI と連続性を数える。
func CheckTS(ts []byte, st *TSStats) {
	last := map[uint16]int{}
	st.Packets = len(ts) / 188
	for i := 0; i < st.Packets; i++ {
		p := ts[i*188 : (i+1)*188]
		if p[0] != 0x47 {
			continue
		}
		if p[1]&0x80 != 0 {
			st.TEI++
		}
		pid := uint16(p[1]&0x1F)<<8 | uint16(p[2])
		if pid == 0x1FFF {
			continue // ヌルパケットの連続性カウンタには意味がない
		}
		afc := (p[3] >> 4) & 0x03
		cc := int(p[3] & 0x0F)
		if afc == 0 || afc == 2 {
			continue // ペイロードなし (afc 0 は予約値)
		}
		prev, ok := last[pid]
		if !ok {
			last[pid] = cc
			continue
		}
		switch {
		case cc == prev:
			st.Duplicates++
		case cc != (prev+1)&0x0F:
			st.Continuity++
			last[pid] = cc
		default:
			last[pid] = cc
		}
	}
}
