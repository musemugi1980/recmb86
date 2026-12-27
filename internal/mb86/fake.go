// SPDX-License-Identifier: MIT
// Copyright (c) 2026 musemugi1980

package mb86

import (
	"fmt"

	"recmb86/internal/usbdev"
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
			return c.Data, nil
		}
		return nil, fmt.Errorf("未対応の requestType 0x%02x", c.RequestType)
	}
	return m
}
