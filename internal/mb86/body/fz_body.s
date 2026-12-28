/* SPDX-License-Identifier: MIT
 * GV-MVP/FZ (MB86H57A) boot0 の IN ハンドラ先行コピーループ
 * (0xE9A74) に差す機材内プログラム本体。設計の根拠は
 * 手元の gateway 設計解析 §4.2 主案 A。
 *
 * 入口の状態 (フック到達時点):
 *   r8 = 0xC4614 (制御ブロック), r9 = wLength, r11 = SETUP ポインタ
 *   制御ブロック +0x44 = 変換後アドレス、+0x48 = wLength
 * 契約: r8–r11 と rp を保つ。使うのは r0/r1/r4/r12/r13 と r8
 * (0xC4614 に戻してから復帰する)。復帰先は 0xE9AA0 (コピーループ直後)。
 *
 * 振る舞い:
 *   - 対象アドレス == 0xC4614 かつ wLength == 64 かつ先頭語が
 *     magic 'FZ86' のときだけ、バッファ上のパケットを処理する。
 *     パケット: +0 magic、+4 連番、+8 操作番号 → 応答では状態、
 *     +12/+16 引数と結果、+20 ABI 版 (1)、+24.. 結果データ。
 *     操作 1 = PING (状態 0、+12 に 1、+20 に 1 を書く)。
 *     操作 2 = PEEK (+12 の CPU アドレスの 1 語を +24 へ返す。
 *     窓アドレスではない: 窓 0x82008 の STATE は CPU 0xF02008)。
 *     未知の操作は状態 5。
 *   - それ以外は元の先行コピーループ (0xE9A74–0xE9A9E) を
 *     そのまま再現してから復帰する。
 *
 * 組み立て: fr30-elf-as でオブジェクトにし、配置アドレスで
 * fr30-elf-ld -Ttext=<base>、fr30-elf-objcopy -O binary で取り出す。
 * 内部の分岐は相対だけを使うため、機械語は配置アドレスに依存しない
 * (絶対参照は復帰先 0xE9AA0 と制御ブロック 0xC4614 のみ)。
 */
	.text
	.global body
body:
	/* --- ディスパッチ判定 --- */
	ldi:32	#0xc4614, r8
	ldi:8	#0x44, r13
	ld	@(r13, r8), r0		/* 変換後アドレス */
	ldi:32	#0xc4614, r1
	cmp	r1, r0
	bne	copy
	ldi:8	#0x48, r13
	lduh	@(r13, r8), r0		/* wLength */
	ldi:8	#0x40, r1
	cmp	r1, r0
	bne	copy
	ld	@r8, r0			/* パケット先頭語 */
	ldi:32	#0x465a3836, r1		/* 'FZ86' */
	cmp	r1, r0
	bne	copy

	/* --- 操作の振り分け (+8 の操作番号) --- */
	ldi:8	#0x8, r13
	ld	@(r13, r8), r0
	ldi:8	#0x1, r1
	cmp	r1, r0
	beq	op_ping
	ldi:8	#0x2, r1
	cmp	r1, r0
	beq	op_peek
	/* 未知の操作: 状態 5 */
	ldi:8	#0x5, r0
	ldi:8	#0x8, r13
	st	r0, @(r13, r8)
	bra	resume

op_ping:
	ldi:8	#0x0, r0
	ldi:8	#0x8, r13
	st	r0, @(r13, r8)		/* 状態 = 0 (OK) */
	ldi:8	#0x1, r0
	ldi:8	#0xc, r13
	st	r0, @(r13, r8)		/* +12 = 1 */
	ldi:8	#0x1, r0
	ldi:8	#0x14, r13
	st	r0, @(r13, r8)		/* +20 = ABI 1 */
	bra	resume

op_peek:
	ldi:8	#0xc, r13
	ld	@(r13, r8), r0		/* +12 = 読むアドレス */
	ld	@r0, r0			/* そのアドレスの 1 語 */
	ldi:8	#0x18, r13
	st	r0, @(r13, r8)		/* +24 へ返す */
	ldi:8	#0x0, r0
	ldi:8	#0x8, r13
	st	r0, @(r13, r8)		/* 状態 = 0 (OK) */
	bra	resume

	/* --- 元の先行コピーループの再現 (0xE9A74–0xE9A9E) --- */
copy:
	ldi:8	#0x6, r13
	lduh	@(r13, r11), r0
	ldi:8	#0x0, r4
	cmp	#0x0, r0
	bls	resume
copy_loop:
	ldi:32	#0xc4614, r8
	ldi:8	#0x44, r13
	ld	@(r13, r8), r0
	mov	r4, r13
	ld	@(r13, r0), r0
	mov	r4, r1
	lsr	#0x2, r1
	lsl	#0x2, r1
	mov	r1, r13
	st	r0, @(r13, r8)
	add	#0x4, r4
	ldi:8	#0x6, r13
	lduh	@(r13, r11), r0
	cmp	r0, r4
	bc	copy_loop

resume:
	ldi:32	#0xe9aa0, r12
	jmp	@r12
	.balign	4
