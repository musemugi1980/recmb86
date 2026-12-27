// SPDX-License-Identifier: MIT
// Copyright (c) 2026 musemugi1980

package mb86

import (
	"bytes"
	"fmt"
)

// 導入と復元の共通の流れ。順序の規範は gateway 設計解析 §4.5 と
// px4_drv の dt295_program.c: 原状保存 → body 書き込み → フック導入。
// 復元はフックを先に戻してから body を戻す (フックを残したまま
// body を消すと、次の転送で壊れた命令を実行するため)。

// Originals は導入前に保存した原状バイト一式。
type Originals struct {
	Hook []byte
	Body []byte
}

// SaveOriginals はフック窓と body 配置先の原状を読む。
func SaveOriginals(t Target, w *Window) (*Originals, error) {
	hook, err := w.Read(t.HookAddr(), t.HookSaveLen())
	if err != nil {
		return nil, fmt.Errorf("フック窓の保存: %w", err)
	}
	body, err := w.Read(t.BodyAddr(), t.BodySaveLen())
	if err != nil {
		return nil, fmt.Errorf("body 域の保存: %w", err)
	}
	return &Originals{Hook: hook, Body: body}, nil
}

// InstallBody は body を 4 バイト単位で書き、読み戻して照合する。
// フックはまだ差さないので、この段階では body は実行されない。
func InstallBody(t Target, w *Window) error {
	body := t.Body()
	if len(body)%4 != 0 {
		return fmt.Errorf("body は 4 の倍数長が必要 (got %d)", len(body))
	}
	if err := w.WriteWords(t.BodyAddr(), body); err != nil {
		return err
	}
	back, err := w.Read(t.BodyAddr(), len(body))
	if err != nil {
		return fmt.Errorf("body の読み戻し: %w", err)
	}
	if !bytes.Equal(back, body) {
		return fmt.Errorf("body の読み戻しが一致しない")
	}
	return nil
}

// Restore は原状へ戻す。フックを先に、body を後に戻す。
func Restore(t Target, w *Window, o *Originals) error {
	if err := t.RestoreHook(w, o.Hook); err != nil {
		return fmt.Errorf("フックの復元: %w", err)
	}
	if err := w.WriteWords(t.BodyAddr(), o.Body); err != nil {
		return fmt.Errorf("body の復元: %w", err)
	}
	return nil
}
