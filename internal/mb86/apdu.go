// SPDX-License-Identifier: MIT
// Copyright (c) 2026 musemugi1980

package mb86

import (
	"fmt"
	"time"
)

// DT295 / DT195 の内蔵カードリーダーで T=1 (ISO 7816-3) の APDU
// 往復を行う。レジスターの読み書きは torne 系のカード UART の
// 作法 (px4_drv の torne_card.c が公開している手順) に倣い、
// T=1 のブロック組み立てと ATR の解析は ISO 7816-3 の仕様から
// 独自に実装した。
const (
	cardSend    = 0xFEA00C
	cardControl = 0xFEA010
	cardTX      = 0xFEA028
	cardSentLRC = 0xFEA038
)

// CardSetBaudrate は ATR の TA1 が示す速度へ UART を切り替える。
// 値の組 (baud / control / cwt / bwt) は速度ごとの実証済みの組で、
// 書き順は baud → control → cwt → bwt。
func CardSetBaudrate(w *Window, rate int) error {
	type speed struct{ baud, control, cwt, bwt uint32 }
	table := map[int]speed{
		9600:  {0xBA7F, 0, 9600, 0},
		19200: {0x5D5D, 1 << 16, 107, 36559},
		38400: {0x2EAE, 1 << 16, 107, 0xFFFF},
	}
	s, ok := table[rate]
	if !ok {
		return fmt.Errorf("未対応のカード速度 %d", rate)
	}
	for _, step := range []cardStep{
		{cardBaud, s.baud, 0},
		{cardControl, s.control, 0},
		{cardCWT, s.cwt, 0},
		{cardBWT, s.bwt, 0},
	} {
		if err := w.WriteU32BE(step.addr, step.value); err != nil {
			return fmt.Errorf("カードレジスター 0x%x への書き: %w", step.addr, err)
		}
	}
	return nil
}

// cardUART は窓経由のカード UART のフレーム読み書き。
// edcLen は EDC の長さ (LRC なら 1、CRC なら 2) で、フレームの
// 完成判定に使う。
type cardUART struct {
	w      *Window
	edcLen int
}

// WriteFrame は 1 フレームを送る: LRC レジスターを 0 に戻し、
// TX へ 1 バイトずつ書いてから送信を開始する。
func (u *cardUART) WriteFrame(frame []byte) error {
	if len(frame) == 0 || len(frame) > 255 {
		return fmt.Errorf("フレーム長が範囲外 (%d)", len(frame))
	}
	if err := u.w.WriteU32BE(cardRecvLRC, 0); err != nil {
		return err
	}
	if err := u.w.WriteU32BE(cardSentLRC, 0); err != nil {
		return err
	}
	for _, b := range frame {
		if err := u.w.WriteU32BE(cardTX, uint32(b)); err != nil {
			return err
		}
	}
	if err := u.w.WriteU32BE(cardIRQ, 0x3FF); err != nil {
		return err
	}
	if err := u.w.WriteU32BE(cardControl, 0x200); err != nil {
		return err
	}
	return u.w.WriteU32BE(cardSend, 1)
}

// ReadFrame は 1 フレーム分 (NAD/PCB/LEN + INF + EDC) が揃うまで
// FIFO を読み集める。timeout までに揃わなければエラー。
func (u *cardUART) ReadFrame(timeout time.Duration) ([]byte, error) {
	deadline := time.Now().Add(timeout)
	var frame []byte
	for time.Now().Before(deadline) {
		fifo, err := u.w.ReadU32BE(cardFIFO)
		if err != nil {
			return nil, err
		}
		count := int(fifo >> 16)
		for i := 0; i < count; i++ {
			v, err := u.w.ReadU32BE(cardRX)
			if err != nil {
				return nil, err
			}
			frame = append(frame, byte(v))
		}
		if len(frame) >= 3 && len(frame) >= 3+int(frame[2])+u.edcLen {
			return frame[:3+int(frame[2])+u.edcLen], nil
		}
		if count == 0 {
			time.Sleep(5 * time.Millisecond)
		}
	}
	return nil, fmt.Errorf("フレーム受信がタイムアウトした (%d バイトまで受信)", len(frame))
}

// ATRParams は ATR から取り出した T=1 のパラメータ。
type ATRParams struct {
	Baudrate     int
	IFSC         int
	UseCRC       bool
	BlockTimeout time.Duration
}

// ParseATR は ATR を ISO 7816-3 の並びで解析する。
// TA1 が速度、T=1 を示す TD の次の次のグループ (TA3/TB3/TC3) が
// IFSC / BWI / EDC 種別を与える。
func ParseATR(atr []byte) (ATRParams, error) {
	p := ATRParams{Baudrate: 9600, IFSC: 32, BlockTimeout: 500 * time.Millisecond}
	if len(atr) < 2 || atr[0] != 0x3B && atr[0] != 0x3F {
		return p, fmt.Errorf("ATR の先頭が違う: % x", atr)
	}
	interfaces := atr[1] >> 4
	historical := int(atr[1] & 0x0F)
	off := 2
	group := 1
	t1Group := false
	hasProtocol := false
	for interfaces != 0 {
		var ta, tb, tc byte
		var hasTA, hasTB, hasTC bool
		if interfaces&0x01 != 0 {
			if off >= len(atr) {
				return p, fmt.Errorf("ATR が途中で切れている")
			}
			ta, hasTA = atr[off], true
			off++
		}
		if interfaces&0x02 != 0 {
			if off >= len(atr) {
				return p, fmt.Errorf("ATR が途中で切れている")
			}
			tb, hasTB = atr[off], true
			off++
		}
		if interfaces&0x04 != 0 {
			if off >= len(atr) {
				return p, fmt.Errorf("ATR が途中で切れている")
			}
			tc, hasTC = atr[off], true
			off++
		}
		if group == 1 && hasTA {
			switch ta {
			case 0x11:
				p.Baudrate = 9600
			case 0x12:
				p.Baudrate = 19200
			case 0x13:
				p.Baudrate = 38400
			default:
				return p, fmt.Errorf("TA1 0x%02x の速度は未対応", ta)
			}
		}
		if t1Group && group >= 3 {
			if hasTA && ta >= 1 && ta <= 254 {
				p.IFSC = int(ta)
			}
			if hasTB {
				bwi := int(tb >> 4)
				wait := 3000
				if bwi < 5 {
					wait = 100 << bwi
				}
				if wait < 500 {
					wait = 500
				}
				p.BlockTimeout = time.Duration(wait) * time.Millisecond
			}
			if hasTC {
				p.UseCRC = tc&0x01 != 0
			}
		}
		if interfaces&0x08 == 0 {
			break
		}
		if off >= len(atr) {
			return p, fmt.Errorf("ATR が途中で切れている")
		}
		td := atr[off]
		off++
		protocol := td & 0x0F
		if protocol != 0 {
			hasProtocol = true
		}
		t1Group = protocol == 1
		interfaces = td >> 4
		group++
	}
	want := off + historical
	if hasProtocol {
		want++
	}
	if len(atr) != want {
		return p, fmt.Errorf("ATR の長さが合わない (解析 %d バイト、実際 %d バイト)", want, len(atr))
	}
	if hasProtocol {
		var x byte
		for _, b := range atr[1:] {
			x ^= b
		}
		if x != 0 {
			return p, fmt.Errorf("ATR の TCK が合わない")
		}
	}
	return p, nil
}

// T=1 の PCB のビット割り当て (ISO 7816-3)。
const (
	t1PCBIBitSeq   = 0x40 // I ブロックの送信連番
	t1PCBIBitChain = 0x20 // I ブロックの連結
	t1PCBRBlock    = 0x80
	t1PCBRSeq      = 0x10
	t1PCBSBlock    = 0xC0
	t1PCBSResponse = 0x20
	t1PCBResynch   = 0x00
	t1PCBIFS       = 0x01
	t1PCBWTX       = 0x03
)

// frameIO は T=1 セッションが使うフレームの読み書き。
type frameIO interface {
	WriteFrame(frame []byte) error
	ReadFrame(timeout time.Duration) ([]byte, error)
}

// T1Session は 1 枚のカードとの T=1 セッション。
type T1Session struct {
	io           frameIO
	useCRC       bool
	ifsc         int
	blockTimeout time.Duration
	opTimeout    time.Duration
	sendSeq      int
	recvSeq      int
}

// NewT1Session は ATR のパラメータからセッションを作る。
func NewT1Session(io frameIO, p ATRParams) *T1Session {
	return &T1Session{
		io: io, useCRC: p.UseCRC, ifsc: p.IFSC,
		blockTimeout: p.BlockTimeout, opTimeout: 3 * time.Second,
	}
}

func (s *T1Session) edc(frame []byte) []byte {
	if s.useCRC {
		crc := t1CRC(frame)
		return []byte{byte(crc >> 8), byte(crc)}
	}
	var lrc byte
	for _, b := range frame {
		lrc ^= b
	}
	return []byte{lrc}
}

// t1CRC は ISO 7816-3 の CRC (生成多項式 0x1021、初期値 0xFFFF)。
func t1CRC(data []byte) uint16 {
	crc := uint16(0xFFFF)
	for _, b := range data {
		v := uint16(b) << 8
		for i := 0; i < 8; i++ {
			if (crc^v)&0x8000 != 0 {
				crc = (crc << 1) ^ 0x1021
			} else {
				crc <<= 1
			}
			v <<= 1
		}
	}
	return crc
}

// sendBlock は NAD=0 の 1 ブロックを送る。
func (s *T1Session) sendBlock(pcb byte, inf []byte) error {
	if len(inf) > 254 {
		return fmt.Errorf("INF が長すぎる (%d)", len(inf))
	}
	frame := []byte{0x00, pcb, byte(len(inf))}
	frame = append(frame, inf...)
	frame = append(frame, s.edc(frame)...)
	return s.io.WriteFrame(frame)
}

// recvBlock は 1 ブロックを受け、PCB と INF を返す。EDC と NAD を検査する。
func (s *T1Session) recvBlock(timeout time.Duration) (byte, []byte, error) {
	frame, err := s.io.ReadFrame(timeout)
	if err != nil {
		return 0, nil, err
	}
	edcLen := 1
	if s.useCRC {
		edcLen = 2
	}
	if len(frame) < 3+edcLen {
		return 0, nil, fmt.Errorf("フレームが短い (%d バイト)", len(frame))
	}
	if frame[0] != 0x00 {
		return 0, nil, fmt.Errorf("NAD が 0 でない (0x%02x)", frame[0])
	}
	inf := frame[3 : len(frame)-edcLen]
	if int(frame[2]) != len(inf) {
		return 0, nil, fmt.Errorf("LEN が合わない (LEN %d、INF %d バイト)", frame[2], len(inf))
	}
	got := frame[len(frame)-edcLen:]
	want := s.edc(frame[:len(frame)-edcLen])
	for i := range want {
		if got[i] != want[i] {
			return 0, nil, fmt.Errorf("EDC が合わない")
		}
	}
	return frame[1], inf, nil
}

// exchangeBlock は 1 ブロックを送り、応答ブロックを受ける。
// タイムアウトと EDC 不一致は blockTimeout で区切って再送する。
// S(WTX) 要求には応答を返して待ち続ける (全体の期限は opTimeout)。
func (s *T1Session) exchangeBlock(pcb byte, inf []byte) (byte, []byte, error) {
	deadline := time.Now().Add(s.opTimeout)
	var lastErr error
	for retry := 0; retry < 3; retry++ {
		if err := s.sendBlock(pcb, inf); err != nil {
			return 0, nil, err
		}
		rpcb, rinf, err := s.recvBlock(s.blockTimeout)
		if err != nil {
			lastErr = err
			continue
		}
		for rpcb == t1PCBSBlock|t1PCBWTX {
			if len(rinf) != 1 || rinf[0] == 0 {
				return 0, nil, fmt.Errorf("WTX 要求の形式が違う")
			}
			if time.Now().After(deadline) {
				return 0, nil, fmt.Errorf("WTX が全体の期限を超えた")
			}
			if err := s.sendBlock(t1PCBSBlock|t1PCBSResponse|t1PCBWTX, rinf); err != nil {
				return 0, nil, err
			}
			rpcb, rinf, err = s.recvBlock(time.Until(deadline))
			if err != nil {
				return 0, nil, err
			}
		}
		return rpcb, rinf, nil
	}
	return 0, nil, fmt.Errorf("ブロック交換が 3 回失敗した: %w", lastErr)
}

// InitT1 は T=1 の初期化: S(RESYNCH) の往復と S(IFS) でこちらの
// 受信可能長 (IFSD) の通知を行う。
func (s *T1Session) InitT1() error {
	s.sendSeq, s.recvSeq = 0, 0
	pcb, inf, err := s.exchangeBlock(t1PCBSBlock|t1PCBResynch, nil)
	if err != nil {
		return fmt.Errorf("RESYNCH: %w", err)
	}
	if pcb != t1PCBSBlock|t1PCBSResponse|t1PCBResynch || len(inf) != 0 {
		return fmt.Errorf("RESYNCH 応答が違う (PCB 0x%02x、%d バイト)", pcb, len(inf))
	}
	ifsd := byte(251)
	if s.useCRC {
		ifsd = 250
	}
	pcb, inf, err = s.exchangeBlock(t1PCBSBlock|t1PCBIFS, []byte{ifsd})
	if err != nil {
		return fmt.Errorf("IFS: %w", err)
	}
	if pcb != t1PCBSBlock|t1PCBSResponse|t1PCBIFS || len(inf) != 1 || inf[0] != ifsd {
		return fmt.Errorf("IFS 応答が違う (PCB 0x%02x、% x)", pcb, inf)
	}
	return nil
}

// Transmit は APDU を送り、応答 APDU (データ + SW) を返す。
// 送信は IFSC 単位に連結し、受信の連結は R ブロックで促す。
func (s *T1Session) Transmit(apdu []byte) ([]byte, error) {
	if len(apdu) == 0 {
		return nil, fmt.Errorf("APDU が空")
	}
	maxINF := s.ifsc
	if maxINF > 251 {
		maxINF = 251
	}
	var lastPCB byte
	var lastINF []byte
	offset := 0
	for offset < len(apdu) {
		n := maxINF
		if offset+n > len(apdu) {
			n = len(apdu) - offset
		}
		more := offset+n < len(apdu)
		pcb := byte(s.sendSeq) * t1PCBIBitSeq
		if more {
			pcb |= t1PCBIBitChain
		}
		accepted := false
		for retry := 0; retry < 3 && !accepted; retry++ {
			rpcb, rinf, err := s.exchangeBlock(pcb, apdu[offset:offset+n])
			if err != nil {
				return nil, err
			}
			lastPCB, lastINF = rpcb, rinf
			if rpcb&0xC0 == t1PCBRBlock {
				// R ブロック: 次の連番を要求されたら受理済み、
				// 現在の連番を要求されたら同じブロックを再送する
				requestedCurrent := (rpcb&t1PCBRSeq != 0) == (s.sendSeq != 0)
				if requestedCurrent {
					continue
				}
				accepted = true
				break
			}
			if rpcb&0x80 == 0 && !more {
				accepted = true
				break
			}
			return nil, fmt.Errorf("予期しない応答ブロック PCB 0x%02x", rpcb)
		}
		if !accepted {
			return nil, fmt.Errorf("I ブロックが受理されない")
		}
		s.sendSeq ^= 1
		offset += n
	}

	// 最後の I ブロックへの応答が R ブロックだった場合は、
	// R ブロックを送ってカードの I ブロック (応答) を促す
	if lastPCB&0xC0 == t1PCBRBlock {
		solicited := false
		for retry := 0; retry < 3 && !solicited; retry++ {
			rpcb, rinf, err := s.exchangeBlock(byte(t1PCBRBlock)+byte(s.recvSeq)*t1PCBRSeq, nil)
			if err != nil {
				return nil, err
			}
			if rpcb&0x80 == 0 {
				lastPCB, lastINF = rpcb, rinf
				solicited = true
				break
			}
			if rpcb&0xC0 != t1PCBRBlock {
				return nil, fmt.Errorf("予期しない応答ブロック PCB 0x%02x", rpcb)
			}
		}
		if !solicited {
			return nil, fmt.Errorf("応答の I ブロックが来ない")
		}
	}

	var resp []byte
	for {
		if lastPCB&0x80 != 0 {
			return nil, fmt.Errorf("応答が I ブロックでない (PCB 0x%02x)", lastPCB)
		}
		if (lastPCB&t1PCBIBitSeq != 0) != (s.recvSeq != 0) {
			return nil, fmt.Errorf("応答の連番が違う (PCB 0x%02x)", lastPCB)
		}
		resp = append(resp, lastINF...)
		s.recvSeq ^= 1
		if lastPCB&t1PCBIBitChain == 0 {
			return resp, nil
		}
		rpcb, rinf, err := s.exchangeBlock(byte(t1PCBRBlock)+byte(s.recvSeq)*t1PCBRSeq, nil)
		if err != nil {
			return nil, err
		}
		lastPCB, lastINF = rpcb, rinf
	}
}

// CardAPDU は電源投入済みのカードと APDU を 1 往復する一連の流れ:
// ATR の解析 → 速度切り替え → T=1 初期化 → Transmit。
// 呼び出し側が CardReset と CardReadATR を済ませておくこと。
func CardAPDU(w *Window, atr, apdu []byte) ([]byte, error) {
	params, err := ParseATR(atr)
	if err != nil {
		return nil, err
	}
	if err := CardSetBaudrate(w, params.Baudrate); err != nil {
		return nil, err
	}
	edcLen := 1
	if params.UseCRC {
		edcLen = 2
	}
	s := NewT1Session(&cardUART{w: w, edcLen: edcLen}, params)
	if err := s.InitT1(); err != nil {
		return nil, err
	}
	return s.Transmit(apdu)
}
