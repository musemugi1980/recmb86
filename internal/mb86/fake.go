// SPDX-License-Identifier: MIT
// Copyright (c) 2026 musemugi1980

package mb86

import (
	"fmt"

	"github.com/musemugi1980/reccommon/usbdev"
)

// FakeDevice はターゲットの Preloads を載せたメモリモデルで
// 窓転送に答える usbdev.Mock を返す。実機なしで probe や導入手順を
// 通すために使う。書き込みはモデルへ反映する。body の実行は
// しないため、Exchange の応答は要求のエコーになる。
func FakeDevice(t Target) *usbdev.Mock {
	mem := make(map[uint32]byte)
	put := func(addr uint32, data []byte) {
		for i, b := range data {
			mem[addr+uint32(i)] = b
		}
	}
	for addr, data := range t.Preloads() {
		put(addr, data)
	}

	m := &usbdev.Mock{}
	m.Handler = func(c usbdev.ControlCall) ([]byte, error) {
		if c.Request != reqWindow {
			return nil, fmt.Errorf("未対応のリクエスト 0x%02x", c.Request)
		}
		addr := uint32(c.Value&0xFF00)<<8 | uint32(c.Index)
		switch c.RequestType {
		case rtWindowIn:
			out := make([]byte, len(c.Data))
			for i := range out {
				out[i] = mem[addr+uint32(i)]
			}
			return out, nil
		case rtWindowOut:
			put(addr, c.Data)
			// XZ の起動書き込みなら、本体の操作をメモリモデルで
			// 代行する (フェイクでも Exchange が通るように)。
			if c.Value == XZTriggerValue && c.Index == uint16(AddrXZTrigger&0xFFFF) {
				emulateXZBody(mem)
			}
			return c.Data, nil
		}
		return nil, fmt.Errorf("未対応の requestType 0x%02x", c.RequestType)
	}
	return m
}

// emulateXZBody は XZ の本体 (郵便受け方式) の操作をメモリ
// モデルで実行する。ポンプは送ったことにして位置だけ進める。
func emulateXZBody(mem map[uint32]byte) {
	get := func(addr uint32) uint32 {
		return uint32(mem[addr])<<24 | uint32(mem[addr+1])<<16 | uint32(mem[addr+2])<<8 | uint32(mem[addr+3])
	}
	put := func(addr, v uint32) {
		mem[addr] = byte(v >> 24)
		mem[addr+1] = byte(v >> 16)
		mem[addr+2] = byte(v >> 8)
		mem[addr+3] = byte(v)
	}
	// 本体は CPU アドレスで参照する。メモリモデルは窓アドレスで
	// 持つので、boot0 の変換範囲 (CPU 0xF00000〜) は窓へ戻す。
	cpuToWindow := func(addr uint32) uint32 {
		if addr >= 0xF00000 && addr < 0xF20000 {
			return 0x80000 + (addr - 0xF00000)
		}
		return addr
	}
	op := get(AddrXZMailbox)
	arg0 := get(AddrXZMailbox + 0x04)
	arg1 := get(AddrXZMailbox + 0x08)
	arg2 := get(AddrXZMailbox + 0x0C)
	switch op {
	case XZOpRead:
		for i := uint32(0); i < arg1; i++ {
			put(AddrXZMailbox+0x40+i*4, get(cpuToWindow(arg0+i*4)))
		}
		put(AddrXZMailbox+0x20, 0)
	case XZOpWrite:
		put(cpuToWindow(arg0), arg1)
		put(AddrXZMailbox+0x24, arg1)
		put(AddrXZMailbox+0x20, 0)
	case XZOpPump:
		base := get(AddrXZMailbox + 0x10)
		end := get(AddrXZMailbox + 0x14)
		next := arg2 + arg0*512
		for next >= end {
			next = base + (next - end)
		}
		put(AddrXZMailbox+0x24, arg0)
		put(AddrXZMailbox+0x28, next)
		put(AddrXZMailbox+0x20, 0)
	}
}
