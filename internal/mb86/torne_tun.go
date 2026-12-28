// SPDX-License-Identifier: MIT
// Copyright (c) 2026 musemugi1980

package mb86

import (
	"fmt"
	"time"
)

// torne の DiB0090 チューナーと、ボード接着 (PLL 比の選択、
// フロントエンドの選局実行、公開 API)。torne_dib.c の後半の
// 移植。レジスター番号は 16 進のまま原典に合わせる。

// dib0090 レジスター 0x1B / 0x24 の有効ビット。
const (
	enIQADC   = 0x0040
	enPLL     = 0x0020
	enBB      = 0x0008
	enLO      = 0x0004
	enBias    = 0x0001
	enDigClk  = 0x0080
	enCrystal = 0x0002
	enUHF     = 0x22E9
	enVHF     = 0x44E9
	enCAB     = 0x88E9
)

// 較正フラグ。
const (
	dcCal      = 0x1
	wbdCal     = 0x2
	tempCal    = 0x4
	captrimCal = 0x8
)

const (
	krosusPllLocked = 0x800
	krosus          = 0x2
	socVersion      = 0x02
	p1ab            = 0x0
	p1c             = 0x1
	p1def           = 0x3
	p1g             = 0x7
	p1g21r2         = 0xF
	mp001           = 0x1
	mp005           = 0x4
	mp008           = 0x6
	mp009           = 0x7
)

const (
	adcTarget   = -220
	gainAlpha   = 5
	wbdAlpha    = 6
	internWait  = 10
	capValueMin = 9
	capValueMax = 40
	hrMin       = 25
	hrMax       = 40
	polyMin     = 0
	polyMax     = 8
	wbdMux      = 0x781
	lpf         = 100
)

// ---- チューナーのレジスターアクセス ----

func (d *torneDib) tunReadReg(reg uint8) uint16 {
	if d.err != nil {
		return 0
	}
	if err := d.tunerGate(dibTunerAddr8); err != nil {
		return 0
	}
	r, err := FZI2CBusTransfer(d.w, dibTunerAddr7, []byte{reg}, 2)
	if err != nil {
		d.record(fmt.Errorf("DiB0090 レジスター %#02x の読み: %w", reg, err))
		return 0
	}
	return uint16(r[0])<<8 | uint16(r[1])
}

func (d *torneDib) tunWriteReg(reg uint8, value uint16) {
	if d.err != nil {
		return
	}
	if err := d.tunerGate(dibTunerAddr8); err != nil {
		return
	}
	_, err := FZI2CBusTransfer(d.w, dibTunerAddr7, []byte{reg, byte(value >> 8), byte(value)}, 0)
	if err != nil {
		d.record(fmt.Errorf("DiB0090 レジスター %#02x の書き: %w", reg, err))
	}
}

func (d *torneDib) tunWriteRegs(reg uint8, values []uint16) {
	for _, v := range values {
		d.tunWriteReg(reg, v)
		reg++
	}
}

func (d *torneDib) tunSetDefaultConfig(n []uint16) {
	for {
		count := n[0]
		if count == 0 {
			return
		}
		reg := uint8(n[1])
		n = n[2:]
		for ; count > 0; count-- {
			d.tunWriteReg(reg, n[0])
			n = n[1:]
			reg++
		}
	}
}

func (d *torneDib) tunIdentify() error {
	v := d.tunReadReg(0x1A)
	if d.err != nil {
		return d.err
	}
	d.tIdP1g = 0
	d.tIdInSoc = 0
	v &^= krosusPllLocked
	d.tIdVersion = uint8(v & 0xFF)
	d.tIdProduct = uint8((v >> 8) & 0xF)
	if d.tIdProduct != krosus {
		return fmt.Errorf("DiB0090: 製品が違う (バージョン %#04x)", v)
	}
	if (d.tIdVersion & 0x3) == socVersion {
		return fmt.Errorf("DiB0090: SoC 版 %#02x は DiB7090 / DiB8096P 用で対象外", d.tIdVersion)
	}
	switch (d.tIdVersion >> 5) & 0x7 {
	case mp001, mp005, mp008, mp009:
	default:
		return fmt.Errorf("DiB0090: パッケージが違う (バージョン %#02x)", d.tIdVersion)
	}
	switch d.tIdVersion & 0x1F {
	case p1g21r2, p1g:
		d.tIdP1g = 1
	case p1def, p1c:
	case p1ab:
		return fmt.Errorf("DiB0090: P1-A/B は無効化されている")
	default:
		return fmt.Errorf("DiB0090: リビジョンが違う (バージョン %#02x)", d.tIdVersion)
	}
	return nil
}

// チューナーのリセットとスリープは復調器の GPIO5 (負論理) と
// GPIO0 が担う。
func (d *torneDib) tunResetLine(onoff int) {
	v := uint8(0)
	if onoff == 0 {
		v = 1
	}
	d.dibSetGpio(5, 0, v)
}

func (d *torneDib) tunSleepLine(onoff int) {
	d.dibSetGpio(0, 0, uint8(onoff))
}

func (d *torneDib) tunResetDigital() {
	var notAnalog uint16
	if cfgAnalogOutput == 0 {
		notAnalog = 1
	}
	d.tunSleepLine(0)
	d.msleep(10)
	d.tunResetLine(1)
	d.msleep(10)
	d.tunResetLine(0)
	d.msleep(10)

	d.tunWriteReg(0x24, enPLL|enCrystal)
	d.tunWriteReg(0x1B, enDigClk|enPLL|enCrystal)
	d.tunWriteReg(0x20, uint16((cfgIOAdcClockRatio-1)<<11|0<<10|1<<9|1<<8|0<<4|0))
	if cfgClkoutDrive != 0 {
		d.tunWriteReg(0x23, uint16(0<<15|notAnalog<<14|2<<10|1<<9|0<<8|
			cfgClkoutDrive<<5|cfgClkoutToBamse<<4|0<<2|0))
	} else {
		d.tunWriteReg(0x23, uint16(0<<15|notAnalog<<14|2<<10|1<<9|0<<8|7<<5|
			cfgClkoutToBamse<<4|0<<2|0))
	}
	pllCfg := d.tunReadReg(0x21)
	if cfgIO_PLLBypass != 0 {
		pllCfg |= cfgIO_PLLBypass << 15
		d.tunWriteReg(0x21, pllCfg)
	}
}

func (d *torneDib) tunWakeup() {
	d.tunSleepLine(0)
	d.tunWriteReg(0x23, d.tunReadReg(0x23)|1<<14)
}

func (d *torneDib) tunDccFreq(fast uint8) {
	if fast != 0 {
		d.tunWriteReg(0x04, 0)
	} else {
		d.tunWriteReg(0x04, 1)
	}
}

func (d *torneDib) tunSetBoost(onoff uint16) {
	d.tBb1Def &^= 0x2000
	d.tBb1Def |= onoff << 13
}

func (d *torneDib) tunSetRfRampPwm(cfg []uint16) {
	d.tRfRamp = cfg
	d.tunWriteReg(0x2A, 0xFFFF)
	d.tunWriteRegs(0x2C, cfg[3:9])
	d.tunWriteRegs(0x3E, cfg[9:11])
}

func (d *torneDib) tunSetBbRampPwm(cfg []uint16) {
	d.tBbRamp = cfg
	boost := uint16(0)
	if cfg[0] > 500 {
		boost = 1
	}
	d.tunSetBoost(boost)
	d.tunWriteReg(0x33, 0xFFFF)
	d.tunWriteRegs(0x35, cfg[3:7])
}

func (d *torneDib) tunPwmGainReset() {
	bbRamp := bbRampPWMNormal
	var rfRamp []uint16
	enPwmRfMux := uint16(1)
	if cfgUsePWMAGC != 0 {
		switch d.tCurrentBand {
		case bandCBand:
			rfRamp = rfRampPWMCband
		case bandVHF:
			rfRamp = rfRampPWMVhf
		case bandUHF:
			rfRamp = rfRampPWMUhf
		}
		if rfRamp != nil {
			d.tunSetRfRampPwm(rfRamp)
		}
		d.tunSetBbRampPwm(bbRamp)
		if rfRamp != nil && ((d.tRfRamp != nil && d.tRfRamp[0] == 0) ||
			(d.tCurrentBand == bandCBand && (d.tIdVersion&0x1F) <= p1def)) {
			enPwmRfMux = 0
		}
		d.tunWriteReg(0x32, enPwmRfMux<<12|enPwmRfMux<<11)
		d.tunWriteReg(0x04, 1)
		d.tunWriteReg(0x39, 1<<10)
	}
}

// ---- ソフトウェア AGC ----

type dibSlope struct {
	rangeValue int16
	slope      int16
}

var dib0090WbdSlopes = []dibSlope{
	{66, 120},
	{600, 170},
	{170, 250},
}

func slopesToScale(slopes []dibSlope, val int16) uint16 {
	var ret uint16
	for i := range slopes {
		var rest uint16
		if val > slopes[i].rangeValue {
			rest = uint16(slopes[i].rangeValue)
		} else {
			rest = uint16(val)
		}
		ret += uint16((int(rest) * int(slopes[i].slope)) / int(slopes[i].rangeValue))
		val -= int16(rest)
	}
	return ret
}

func (d *torneDib) tunWbdToDb(wbd uint16) int16 {
	wbd &= 0x3FF
	if wbd < d.tWbdOffset {
		wbd = 0
	} else {
		wbd -= d.tWbdOffset
	}
	return int16(-640 + int16(slopesToScale(dib0090WbdSlopes, int16(wbd))))
}

func (d *torneDib) tunWbdTargetFor() {
	offset := uint16(250)
	if d.tCurrentBand == bandVHF {
		offset = cfgWbdVHFOffset
	}
	if d.tCurrentBand == bandCBand {
		offset = cfgWbdCBandOffset
	}
	d.tWbdTarget = d.tunWbdToDb(d.tWbdOffset + offset)
}

// rampAt は表の範囲外では 0 を返す (原典は表の先を読む Linux
// の挙動を 0 で置き換えている)。
func rampAt(ramp []uint16, index int) uint16 {
	if index < len(ramp) {
		return ramp[index]
	}
	return 0
}

func rampLen(ramp []uint16) int {
	return len(ramp)
}

func (d *torneDib) tunGainApply(gainDelta, topDelta int16, force bool) {
	var gainReg [4]uint16
	regs := [4]uint8{0x08, 0x0A, 0x0F, 0x01}

	if topDelta < -511 {
		topDelta = -511
	}
	if topDelta > 511 {
		topDelta = 511
	}
	if force {
		topDelta = int16(int32(topDelta) * (1 << wbdAlpha))
		gainDelta = int16(int32(gainDelta) * (1 << gainAlpha))
	}

	if int32(topDelta) >= int32(int16(uint16(d.tRfRamp[0]<<wbdAlpha)))-int32(d.tRfGainLimit) {
		d.tRfGainLimit = int16(uint16(d.tRfRamp[0] << wbdAlpha))
	} else {
		d.tRfGainLimit += topDelta
	}
	if d.tRfGainLimit < 0 {
		d.tRfGainLimit = 0
	}

	gain := uint16((uint16(d.tRfGainLimit>>wbdAlpha) + d.tBbRamp[0]) << gainAlpha)
	if int32(gainDelta) >= int32(int16(gain))-int32(d.tCurrentGain) {
		d.tCurrentGain = int16(gain)
	} else {
		d.tCurrentGain += gainDelta
	}
	if d.tCurrentGain < 0 {
		d.tCurrentGain = 0
	}

	gain = uint16(d.tCurrentGain >> gainAlpha)

	var rf, bb uint16
	if gain > uint16(d.tRfGainLimit>>wbdAlpha) {
		rf = uint16(d.tRfGainLimit >> wbdAlpha)
		bb = gain - rf
		if bb > d.tBbRamp[0] {
			bb = d.tBbRamp[0]
		}
	} else {
		rf = gain
		bb = 0
	}
	d.tGain[0] = rf
	d.tGain[1] = bb

	ramp := d.tRfRamp
	rlen := rampLen(ramp)
	at := 1
	ref := rf
	for i := 0; i < 7; i++ {
		g0 := int(rampAt(ramp, at))
		g1 := int(rampAt(ramp, at+1))
		g2 := int(rampAt(ramp, at+2))
		var v uint16
		if g0 == 0 || int(ref) < g1-g0 {
			v = 0
		} else if int(ref) >= g1 {
			v = uint16(g2)
		} else {
			v = uint16((int(ref) - (g1 - g0)) * g2 / g0)
		}
		switch i {
		case 0:
			gainReg[0] = v
		case 1:
			gainReg[0] |= v << 7
		case 2:
			gainReg[1] = v
		case 3:
			gainReg[1] |= v << 7
		case 4:
			gainReg[2] = v | d.tRfLtDef
		case 5:
			gainReg[3] = v << 3
		case 6:
			gainReg[3] |= v << 8
		}
		at += 3
		if i == 4 {
			ramp = d.tBbRamp
			rlen = rampLen(ramp)
			at = 1
			ref = bb
		}
		_ = rlen
	}
	gainReg[3] |= d.tBb1Def
	gainReg[3] |= uint16((bb % 10) * 100 / 125)

	for i := 0; i < 4; i++ {
		v := gainReg[i]
		if force || d.tGainReg[i] != v {
			d.tGainReg[i] = v
			d.tunWriteReg(regs[i], v)
		}
	}
}

func (d *torneDib) tunSetRfRamp(cfg []uint16) {
	d.tRfRamp = cfg
}

func (d *torneDib) tunSetBbRamp(cfg []uint16) {
	d.tBbRamp = cfg
	boost := uint16(0)
	if cfg[0] > 500 {
		boost = 1
	}
	d.tunSetBoost(boost)
}

func (d *torneDib) tunGetSlowAdcVal() uint32 {
	return uint32(d.tunReadReg(0x1D))
}

// tunGainControl はソフトウェア AGC を 1 段階進め、待ち
// (ms) を返す。
func (d *torneDib) tunGainControl() int {
	ret := 10
	applyGainImmediately := true
	var wbdError, adcError int16

	if d.tTuneState == agcStart {
		d.tAgcFreeze = 0
		d.tunWriteReg(0x04, 0x0)
		if d.tCurrentBand == bandVHF && d.tIdP1g == 0 {
			d.tunSetRfRamp(rfRampPWMVhf)
			d.tunSetBbRamp(bbRampPWMNormal)
		} else if d.tCurrentBand == bandCBand && d.tIdP1g == 0 {
			d.tunSetRfRamp(rfRampPWMCband)
			d.tunSetBbRamp(bbRampPWMNormal)
		} else if (d.tCurrentBand == bandCBand || d.tCurrentBand == bandVHF) && d.tIdP1g != 0 {
			d.tunSetRfRamp(rfRampPWMCband7090p)
			d.tunSetBbRamp(bbRampPWMNormalSocs)
		} else {
			d.tunSetRfRamp(rfRampPWMUhf)
			d.tunSetBbRamp(bbRampPWMNormal)
		}
		d.tunWriteReg(0x32, 0)
		d.tunWriteReg(0x39, 0)
		d.tunWbdTargetFor()
		d.tRfGainLimit = int16(uint16(d.tRfRamp[0] << wbdAlpha))
		d.tCurrentGain = int16(uint16(uint16((d.tRfRamp[0]+d.tBbRamp[0])/2) << gainAlpha))
		d.tTuneState = agcStep0
	} else if d.tAgcFreeze == 0 {
		cnt := 1
		var wbd int16
		if d.tTuneState == agcStep0 {
			cnt = 5
		}
		for i := 0; i < cnt; i++ {
			wbd += d.tunWbdToDb(uint16(d.tunGetSlowAdcVal()))
		}
		wbd /= int16(cnt)
		wbdError = d.tWbdTarget - wbd

		if d.tTuneState == agcStep0 {
			if wbdError < 0 && d.tRfGainLimit > 0 && d.tIdP1g == 0 {
				ltg2 := (d.tRfLtDef >> 10) & 0x7
				if d.tCurrentBand == bandCBand && ltg2 != 0 {
					ltg2 >>= 1
					d.tRfLtDef &= ltg2 << 10
				}
			} else {
				d.tAgcStep = 0
				d.tTuneState = agcStep1
			}
		} else {
			adc := d.dibGetAdcPower(1)
			adc = int32((int64(adc)*355774 + (1 << 20)) >> 21)
			adcError = int16(adcTarget - adc)
			if d.tTuneState == agcStep1 {
				step := d.tAgcStep
				d.tAgcStep++
				if iabs16(adcError) < 50 || step > 5 {
					d.tunWriteReg(0x02, 1<<15|3<<11|6<<6|32)
					d.tunWriteReg(0x04, 0x01)
					d.tTuneState = agcStop
				}
			} else {
				ret = 100
				applyGainImmediately = false
			}
		}
	}

	if d.tAgcFreeze == 0 {
		d.tunGainApply(adcError, wbdError, applyGainImmediately)
	}
	return ret
}

func iabs16(v int16) int16 {
	if v < 0 {
		return -v
	}
	return v
}

func (d *torneDib) tunSetDcServo(dcServoCutoff uint8) {
	if dcServoCutoff < 4 {
		d.tunWriteReg(0x04, uint16(dcServoCutoff))
	}
}

func (d *torneDib) tunGetWbdTarget() uint16 {
	fMhz := d.c.frequency / 1000000
	currentTemp := int32(d.tTemperature)
	index := 0
	for fMhz > uint32(d.tCurrentWbdTable[index].maxFreq) {
		index++
	}
	wbd := &d.tCurrentWbdTable[index]
	if currentTemp < 0 {
		currentTemp = 0
	}
	if currentTemp > 128 {
		currentTemp = 128
	}
	d.tWbdmux &^= 7 << 13
	if wbd.wbdGain != 0 {
		d.tWbdmux |= uint16(wbd.wbdGain) << 13
	} else {
		d.tWbdmux |= 4 << 13
	}
	d.tunWriteReg(0x10, d.tWbdmux)
	wbdThot := int32(uint32(wbd.offsetHot) - ((uint32(wbd.slopeHot) * fMhz) >> 6))
	wbdTcold := int32(uint32(wbd.offsetCold) - ((uint32(wbd.slopeCold) * fMhz) >> 6))
	wbdTcold += ((wbdThot - wbdTcold) * currentTemp) >> 7
	d.tWbdTarget = d.tunWbdToDb(uint16(int32(d.tWbdOffset) + wbdTcold))
	return uint16(int32(d.tWbdOffset) + wbdTcold)
}

// tunSetEfuse は工場で焼かれたベースバンドの調整値を読み、
// ヒューズが空白なら測定から求める。
func (d *torneDib) tunSetEfuse() {
	e2 := d.tunReadReg(0x26)
	e4 := d.tunReadReg(0x28)
	var n uint8
	if int(d.tIdVersion) == p1def || int(d.tIdVersion) == p1g || e2 == 0xFFFF {
		d.tunWriteReg(0x22, 0x10)
		cal := (d.tunReadReg(0x22) >> 6) & 0x3FF
		if cal < 670 || cal == 1023 {
			cal = 850
		}
		n = uint8(165 - ((int(cal) * 10) >> 6))
		e2 = uint16(3<<12 | 34<<6 | uint16(n))
		e4 = e2
	}
	if e2 != e4 {
		e2 &= e4
	}
	if e2 != 0xFFFF {
		c := uint8(e2 & 0x3F)
		n = uint8((e2 >> 12) & 0xF)
		h := uint8((e2 >> 6) & 0x3F)
		if c >= capValueMax || c <= capValueMin {
			c = 32
		} else {
			c += 14
		}
		if h >= hrMax || h <= hrMin {
			h = 34
		}
		if n >= polyMax || n <= polyMin {
			n = 3
		}
		d.tunWriteReg(0x13, uint16(h)<<10)
		e2 = uint16(n)<<11 | uint16(h>>2)<<6 | uint16(c)
		d.tunWriteReg(0x2, e2)
	}
}

func (d *torneDib) tunReset() error {
	d.tunResetDigital()
	if err := d.tunIdentify(); err != nil {
		return err
	}
	if (d.tunReadReg(0x1A)>>5)&0x2 != 0 {
		d.tunWriteReg(0x1B, enIQADC|enBB|enBias|enDigClk|enPLL|enCrystal)
	} else {
		d.tunWriteReg(0x1B, enDigClk|enPLL|enCrystal)
	}
	d.tunSetDefaultConfig(dib0090Defaults)
	if d.tIdP1g != 0 {
		d.tunSetDefaultConfig(dib0090P1gAdditionalDefaults)
	}
	if (d.tIdVersion & 0x1F) >= p1def {
		d.tunSetEfuse()
	}
	if cfgForceCrystalMode != 0 {
		d.tunWriteReg(0x14, cfgForceCrystalMode&3)
	} else if cfgIOClockKHz >= 24000 {
		d.tunWriteReg(0x14, 1)
	} else {
		d.tunWriteReg(0x14, 2)
	}
	d.tCalibrate = dcCal | wbdCal | tempCal
	return d.err
}

func (d *torneDib) registerTuner() error {
	d.tCurrentWbdTable = dib8090WbdTable
	return d.tunReset()
}

func steps_(u int8) int8 {
	if u > 15 {
		return u - 16
	}
	return u
}

func (d *torneDib) tunGetOffset() int {
	ret := internWait * 10
	switch d.tTuneState {
	case tunerStep2:
		d.tunWriteReg(0x1F, 0x7)
		d.tTuneState = tunerStep3
	case tunerStep3:
		d.tAdcDiff = int16(d.tunReadReg(0x1D))
		d.tunWriteReg(0x1F, 0x4)
		d.tTuneState = tunerStep4
	case tunerStep4:
		d.tAdcDiff = int16(int32(d.tAdcDiff) - int32(d.tunReadReg(0x1D)))
		d.tTuneState = tunerStep5
		ret = 0
	}
	return ret
}

func (d *torneDib) tunSetTrim() {
	dc := &d.tDc[d.tDcNext]
	val := &d.tBb6
	if dc.addr == 0x07 {
		val = &d.tBb7
	}
	*val &^= 0x1F << dc.offset
	*val |= uint16(int32(d.tStep) << dc.offset)
	d.tunWriteReg(dc.addr, *val)
}

func (d *torneDib) tunDcStep0() {
	dc := &d.tDc[d.tDcNext]
	d.tunWriteReg(0x01, dc.bb1)
	d.tunWriteReg(0x07, d.tBb7|uint16(dc.i)<<7)
	d.tStep = 0
	d.tMinAdcDiff = 1023
	d.tTuneState = tunerStep1
}

func (d *torneDib) tunDcOffsetCalibration() int {
	ret := 0
	switch d.tTuneState {
	case tunerStart:
		d.tBb6 = 0
		d.tBb7 = 0x040D
		reg := d.tunReadReg(0x24) & 0x0FFB
		d.tunWriteReg(0x24, reg)
		d.tWbdmux = d.tunReadReg(0x10)
		d.tunWriteReg(0x10, (d.tWbdmux&^(0xFF<<3))|0x7<<3|0x3)
		d.tunWriteReg(0x23, d.tunReadReg(0x23)&^(1<<14))
		d.tDc = dcTable
		if d.tIdP1g != 0 {
			d.tDc = dcP1gTable
		}
		d.tDcNext = 0
		d.tunDcStep0()
		ret = 50
	case tunerStep0:
		d.tunDcStep0()
		ret = 50
	case tunerStep1:
		d.tunSetTrim()
		d.tTuneState = tunerStep2
	case tunerStep2, tunerStep3, tunerStep4:
		ret = d.tunGetOffset()
	case tunerStep5:
		dc := &d.tDc[d.tDcNext]
		if d.tStep == 0 && d.tAdcDiff < 0 {
			d.tMinAdcDiff = -1023
		}
		if d.tStep == 0 {
			if dc.pga != 0 && d.tAdcDiff < 0 {
				d.tStep = 0x10
			}
			if dc.pga == 0 && d.tAdcDiff > 0 {
				d.tStep = 0x10
			}
		}
		if (uint16(d.tAdcDiff)&0x8000) == (uint16(d.tMinAdcDiff)&0x8000) && steps_(d.tStep) < 15 {
			d.tStep++
			d.tMinAdcDiff = d.tAdcDiff
			d.tTuneState = tunerStep1
		} else {
			if iabs16(d.tAdcDiff) > iabs16(d.tMinAdcDiff) {
				d.tStep--
			}
			d.tunSetTrim()
			d.tDcNext++
			if d.tDc[d.tDcNext].addr == 0 {
				d.tTuneState = tunerStep6
			} else {
				d.tTuneState = tunerStep0
			}
		}
	case tunerStep6:
		d.tunWriteReg(0x07, d.tBb7&^0x0008)
		d.tunWriteReg(0x1F, 0x7)
		d.tTuneState = tunerStart
		d.tCalibrate &^= dcCal
	}
	return ret
}

func (d *torneDib) tunWbdCalibration() int {
	switch d.tTuneState {
	case tunerStart:
		index := 0
		for d.tCurrentRf/1000 > uint32(d.tCurrentWbdTable[index].maxFreq) {
			index++
		}
		wbd := &d.tCurrentWbdTable[index]
		var wbdGain uint8
		if wbd.wbdGain != 0 {
			wbdGain = wbd.wbdGain
		} else {
			wbdGain = 4
		}
		if wbdGain == d.tWbdCalibrationGain {
			d.tTuneState = tunerStart
			d.tCalibrate &^= wbdCal
			return 0
		}
		d.tunWriteReg(0x10, uint16(0x1B81|1<<10|uint16(wbdGain)<<13|1<<3))
		d.tunWriteReg(0x24, (enUHF&0x0FFF)|1<<1)
		d.tTuneState = tunerStep0
		d.tWbdCalibrationGain = wbdGain
		return 90
	case tunerStep0:
		d.tWbdOffset = uint16(d.tunGetSlowAdcVal())
		d.tTuneState = tunerStart
		d.tCalibrate &^= wbdCal
	}
	return 0
}

func (d *torneDib) tunSetBandwidth() {
	var tmp uint16
	bandwidthKhz := d.c.bandwidthHz / 1000
	switch {
	case bandwidthKhz <= 5000:
		tmp = 3 << 14
	case bandwidthKhz <= 6000:
		tmp = 2 << 14
	case bandwidthKhz <= 7000:
		tmp = 1 << 14
	default:
		tmp = 0 << 14
	}
	d.tBb1Def &^= 0xC000
	d.tBb1Def |= tmp
	d.tunWriteReg(0x01, d.tBb1Def)
	d.tunWriteReg(0x03, 0x6008)
	d.tunWriteReg(0x04, 0x1)
	d.tunWriteReg(0x02, 5<<11|8<<6|(22&0x3F))
	d.tunWriteReg(0x05, 0xABCD)
}

// tunCaptrimSearch: P1G はハードウェア探索、それ以前は
// コンデンサートリムを二分探索する。
func (d *torneDib) tunCaptrimSearch() int {
	ret := 0
	lo4 := uint16(0xE900)
	switch d.tTuneState {
	case tunerStart:
		d.tunWriteReg(0x10, 0x2B1)
		d.tunWriteReg(0x1E, 0x0032)
		if d.tTunerIsTuned == 0 {
			if d.tIdP1g == 0 {
				d.tStep = 64
				d.tCaptrim = 64
				d.tFcaptrim = 64
			}
			d.tCurrentRf = d.tRfRequest
		} else {
			if d.tIdP1g == 0 {
				d.tStep = 4
				d.tCaptrim = int8(d.tunReadReg(0x18) & 0x7F)
				d.tFcaptrim = d.tCaptrim
			}
		}
		d.tAdcDiff = 3000
		d.tTuneState = tunerStep0
	case tunerStep0:
		if d.tIdP1g != 0 {
			ratio := uint16(31)
			d.tunWriteReg(0x40, 3<<7|ratio<<2|1<<1|1)
			d.tunReadReg(0x40)
			ret = 50
		} else {
			d.tStep /= 2
			d.tunWriteReg(0x18, lo4|uint16(d.tCaptrim))
		}
		d.tTuneState = tunerStep1
	case tunerStep1:
		if d.tIdP1g != 0 {
			d.tunWriteReg(0x40, 0x18C|0<<1|0)
			d.tunReadReg(0x40)
			d.tFcaptrim = int8(d.tunReadReg(0x18) & 0x7F)
			d.tTuneState = tunerStep3
		} else {
			adc := uint16(d.tunGetSlowAdcVal())
			var adcTargetVal int16
			var stepSign int8
			if d.tRest == 0 {
				adcTargetVal = 200
			} else {
				adcTargetVal = 400
			}
			if int(adc) >= int(adcTargetVal) {
				adc -= uint16(adcTargetVal)
				stepSign = -1
			} else {
				adc = uint16(adcTargetVal) - adc
				stepSign = 1
			}
			if int(adc) < int(d.tAdcDiff) {
				d.tAdcDiff = int16(adc)
				d.tFcaptrim = d.tCaptrim
			}
			d.tCaptrim += stepSign * d.tStep
			if d.tStep >= 1 {
				d.tTuneState = tunerStep0
			} else {
				d.tTuneState = tunerStep2
			}
			ret = 25
		}
	case tunerStep2:
		d.tunWriteReg(0x18, lo4|uint16(d.tFcaptrim))
		d.tTuneState = tunerStep3
	case tunerStep3:
		d.tCalibrate &^= captrimCal
		d.tTuneState = tunerStep0
	}
	return ret
}

func (d *torneDib) tunGetTemperature() int {
	ret := 15
	switch d.tTuneState {
	case tunerStart:
		d.tWbdmux = d.tunReadReg(0x10)
		d.tunWriteReg(0x10, (d.tWbdmux&^(0xFF<<3))|0x8<<3)
		d.tBias = d.tunReadReg(0x13)
		d.tunWriteReg(0x13, d.tBias|0x3<<8)
		d.tTuneState = tunerStep0
	case tunerStep0:
		d.tAdcDiff = int16(d.tunGetSlowAdcVal())
		d.tunWriteReg(0x13, (d.tBias&^(0x3<<8))|0x2<<8)
		d.tTuneState = tunerStep1
	case tunerStep1:
		val := int16(d.tunGetSlowAdcVal())
		d.tTemperature = int16(((int32(val)-int32(d.tAdcDiff))*180)>>8) + 55
		d.tTuneState = tunerStep2
	case tunerStep2:
		d.tunWriteReg(0x13, d.tBias)
		d.tunWriteReg(0x10, d.tWbdmux)
		d.tTuneState = tunerStart
		d.tCalibrate &^= tempCal
		if cfgAnalogOutput == 0 {
			d.tunWriteReg(0x23, d.tunReadReg(0x23)|1<<14)
		}
	default:
		ret = 0
	}
	return ret
}

// tunTune はチューナーの状態機械を 1 段階進め、待ち
// (0.1 ms 単位) を返す。
func (d *torneDib) tunTune() uint32 {
	tune := d.tCurrentTuneTable
	pll := d.tCurrentPllTable
	c := &d.c
	ret := uint32(10)

	if d.tTuneState == tunerStart {
		if d.tCalibrate&(dcCal|tempCal|wbdCal) != 0 {
			d.tunWriteReg(0x23, d.tunReadReg(0x23)&^(1<<14))
		} else if cfgAnalogOutput == 0 {
			d.tunWriteReg(0x23, d.tunReadReg(0x23)|1<<14)
		}
	}

	if d.tCalibrate&dcCal != 0 {
		return uint32(d.tunDcOffsetCalibration())
	}
	if d.tCalibrate&wbdCal != 0 {
		if d.tCurrentRf == 0 {
			d.tCurrentRf = c.frequency / 1000
		}
		return uint32(d.tunWbdCalibration())
	}
	if d.tCalibrate&tempCal != 0 {
		return uint32(d.tunGetTemperature())
	}
	if d.tCalibrate&captrimCal != 0 {
		return uint32(d.tunCaptrimSearch())
	}

	switch d.tTuneState {
	case tunerStart:
		d.tCurrentBand = bandOfFrequency(c.frequency / 1000)
		offset := int32(cfgFreqOffsetKHzVHF)
		if d.tCurrentBand == bandUHF {
			offset = cfgFreqOffsetKHzUHF
		}
		d.tRfRequest = c.frequency/1000 + uint32(offset)

		if d.tCurrentRf != d.tRfRequest || int(d.tCurrentStandard) != c.deliverySystem {
			d.tTunerIsTuned = 0
			d.tCurrentRf = 0
			d.tCurrentStandard = 0

			var tuneTable []dibTuningEntry
			if d.tIdP1g != 0 {
				tuneTable = dib0090P1gTuningTable
			} else {
				tuneTable = dib0090TuningTable
			}

			tmp := (d.tIdVersion >> 5) & 0x7
			if tmp == mp005 || tmp == mp009 {
				if d.tCurrentBand == bandFM || d.tCurrentBand == bandCBand || d.tCurrentBand == bandVHF {
					d.tCurrentBand = bandCBand
					if d.tIdP1g != 0 {
						tuneTable = dib0090P1gTuningTableFmVhfOnCband
					} else {
						tuneTable = dib0090TuningTableFmVhfOnCband
					}
				}
			}

			var pllTable []dibPllEntry
			if d.tIdP1g != 0 {
				pllTable = dib0090P1gPllTable
			} else {
				pllTable = dib0090PllTable
			}

			tuneIndex := 0
			for d.tRfRequest > tuneTable[tuneIndex].maxFreq && tuneIndex < len(tuneTable)-1 {
				tuneIndex++
			}
			pllIndex := 0
			for d.tRfRequest > pllTable[pllIndex].maxFreq && pllIndex < len(pllTable)-1 {
				pllIndex++
			}
			tune = &tuneTable[tuneIndex]
			pll = &pllTable[pllIndex]
			d.tCurrentTuneTable = tune
			d.tCurrentPllTable = pll

			d.tunWriteReg(0x0B, 0xB800|uint16(tune.switchTrim))

			vcofKhz := (uint32(pll.hfdiv) * d.tRfRequest) * 2
			fRef := uint32(cfgIOClockKHz)
			if cfgFRefClockRatio != 0 {
				fRef /= cfgFRefClockRatio
			}
			fbDiv := vcofKhz / uint32(pll.topresc) / fRef
			rest := vcofKhz/uint32(pll.topresc) - fbDiv*fRef
			if rest < lpf {
				rest = 0
			} else if rest < 2*lpf {
				rest = 2 * lpf
			} else if rest > fRef-lpf {
				rest = 0
				fbDiv++
			} else if rest > fRef-2*lpf {
				rest = fRef - 2*lpf
			}
			rest = (rest * 6528) / (fRef / 10)
			d.tRest = rest

			var lo5 uint16
			if rest == 0 {
				if pll.vcoBand != 0 {
					lo5 = 0x049F
				} else {
					lo5 = 0x041F
				}
			} else {
				if pll.vcoBand != 0 {
					lo5 = 0x049E
				} else if cfgAnalogOutput != 0 {
					lo5 = 0x041D
				} else {
					lo5 = 0x041C
				}
			}
			if d.tIdP1g != 0 {
				lo5 = 0x42C
			}
			lo5 |= uint16(pll.hfdivCode)<<11 | uint16(pll.vcoBand)<<7

			var lo6 uint16
			if cfgIO_PLLIntLoopFilt == 0 {
				if d.tIdP1g != 0 || rest == 0 {
					lo6 = 0xFFF8
				} else {
					lo6 = 0xFF28
				}
			} else {
				lo6 = cfgIO_PLLIntLoopFilt << 3
			}

			den := uint16(1)
			if rest > 0 {
				lo6 |= 1<<2 | 2
				den = 255
			}
			d.tunWriteReg(0x15, uint16(fbDiv))
			if cfgFRefClockRatio != 0 {
				d.tunWriteReg(0x16, den<<8|cfgFRefClockRatio)
			} else {
				d.tunWriteReg(0x16, den<<8|1)
			}
			d.tunWriteReg(0x17, uint16(rest))
			d.tunWriteReg(0x19, lo5)
			d.tunWriteReg(0x1C, lo6)

			lo6 = tune.tunerEnable
			if cfgAnalogOutput != 0 {
				lo6 = (lo6 & 0xFF9F) | 0x2
			}
			usePwm := uint16(0)
			if cfgUsePWMAGC != 0 {
				usePwm = 1
			}
			d.tunWriteReg(0x24, lo6|enLO|usePwm*enCrystal)
		}

		d.tCurrentRf = d.tRfRequest
		d.tCurrentStandard = uint8(c.deliverySystem)
		ret = 20
		d.tCalibrate = captrimCal

	case tunerStep0:
		index := 0
		for d.tCurrentRf/1000 > uint32(d.tCurrentWbdTable[index].maxFreq) {
			index++
		}
		wbd := &d.tCurrentWbdTable[index]
		d.tunWriteReg(0x1E, 0x07FF)
		gain := uint16(4)
		if wbd.wbdGain != 0 {
			gain = uint16(wbd.wbdGain)
		}
		d.tWbdmux = gain<<13 | 3<<11 | (wbdMux | uint16(cfgUsePWMAGC)<<1)
		d.tunWriteReg(0x10, d.tWbdmux)
		if tune.tunerEnable == enCAB && d.tIdP1g != 0 {
			d.tunWriteReg(0x09, tune.lnaBias)
			d.tunWriteReg(0x0B, 0xB800|uint16(tune.lnaTune)<<6|uint16(tune.switchTrim))
		} else {
			d.tunWriteReg(0x09, uint16(tune.lnaTune)<<5|tune.lnaBias)
		}
		d.tunWriteReg(0x0C, tune.v2i)
		d.tunWriteReg(0x0D, tune.mix)
		d.tunWriteReg(0x0E, tune.load)
		d.tTuneState = tunerStep1

	case tunerStep1:
		d.tRfLtDef = 0x7C00
		d.tunSetBandwidth()
		d.tTunerIsTuned = 1
		d.tCalibrate |= wbdCal
		d.tCalibrate |= tempCal
		d.tTuneState = tunerStop

	default:
		ret = callbackTimeNever
	}
	return ret
}

// tunSetParams はチューナーの状態機械を最後まで回す。
func (d *torneDib) tunSetParams() error {
	d.tTuneState = tunerStart
	for {
		ret := d.tunTune()
		if ret == callbackTimeNever || d.err != nil {
			break
		}
		ret = 10 * (ret + 99) / 100
		d.msleep(uint(ret))
		if d.tTuneState == tunerStop {
			break
		}
	}
	return d.err
}

// dib8090ComputePllParameters: PLL 比 17–20 のうち、ADC
// クロックの高調波がチャンネルから最も遠いものを選ぶ。
func dib8090ComputePllParameters(frequencyHz uint32) uint8 {
	optimalPllRatio := uint8(20)
	var max uint32
	for pllRatio := uint8(17); pllRatio <= 20; pllRatio++ {
		freqAdc := uint32(12 * uint32(pllRatio) * (1 << 8) / 16)
		ratio := ((frequencyHz / 1000) * (1 << 8) / 1000) / freqAdc
		rest := ((frequencyHz / 1000) * (1 << 8) / 1000) - ratio*freqAdc
		if rest > freqAdc/2 {
			rest = freqAdc - rest
		}
		if rest > max && rest > 717 {
			optimalPllRatio = pllRatio
			max = rest
		}
	}
	return optimalPllRatio
}

// setParamOverride はチューナーの set_params (基板接着)。
func (d *torneDib) setParamOverride() error {
	c := &d.c
	band := bandOfFrequency(c.frequency / 1000)

	switch band {
	case bandUHF:
		d.dibSetGpio(3, 0, 0)
	default:
		d.dibSetGpio(3, 0, 1)
	}

	if err := d.tunSetParams(); err != nil {
		return err
	}
	if c.bandwidthHz != 6000000 {
		return fmt.Errorf("DiB8096: 6 MHz 以外の帯域は対象外")
	}

	d.updatePll(&dib8090PllConfig12MHz, c.bandwidthHz/1000, 0)
	pllRatio := dib8090ComputePllParameters(c.frequency)
	var timf uint32
	switch pllRatio {
	case 17:
		timf = 21387946
	case 18:
		timf = 20199727
	case 19:
		timf = 19136583
	default:
		timf = 18179756
	}
	d.updatePll(&dib8090PllConfig12MHz, c.bandwidthHz/1000, pllRatio)
	d.ctrlTimf(timfSet, timf)

	if band != bandCBand {
		target := uint16((int(d.tunGetWbdTarget())*8*18/33 + 1) / 2)
		d.setWbdRef(target)
	}

	if band == bandCBand {
		d.tTuneState = agcStart
		for {
			wait := d.tunGainControl()
			d.msleep(uint(wait))
			if d.err != nil {
				return d.err
			}
			switch d.tTuneState {
			case agcStep0:
				d.dibSetGpio(6, 0, 1)
			case agcStep1:
				if uint16(d.tRfGainLimit) < 2000 {
					d.dibSetGpio(6, 0, 0)
				}
			}
			if d.tTuneState >= agcStop {
				break
			}
		}
		d.tunPwmGainReset()
		d.pwmAgcReset()
		d.tuneState = demodStart
	} else {
		d.tunPwmGainReset()
	}
	return d.err
}

// dibSetFrontend は単一フロントエンドの選局: チューナーを
// 合わせ、AGC を立ち上げ、復調器の状態機械を最後まで回す。
func (d *torneDib) dibSetFrontend() error {
	c := &d.c
	if c.frequency == 0 {
		return fmt.Errorf("DiB8000: 選局する周波数がない")
	}
	if c.bandwidthHz == 0 {
		c.bandwidthHz = 6000000
	}
	c.deliverySystem = systemISDBT

	d.setDiversityIn(1)
	if err := d.dibSetOutputMode(outmodeHighZ); err != nil {
		return err
	}
	if err := d.setParamOverride(); err != nil {
		return err
	}

	d.tuneState = agcStart
	d.setDiversityIn(0)
	for {
		wait := d.agcStartup()
		if wait == 0 || d.err != nil {
			break
		}
		wait = 10 * (wait + 99) / 100
		d.msleep(uint(wait))
		if d.tuneState == agcStop {
			break
		}
	}
	if d.err != nil {
		return d.err
	}

	d.tuneState = demodStart
	giveUp := d.nowMs() + 5000
	active := true
	for active {
		var callbackMs uint64
		haveCallback := false
		delay := d.dibTune()
		if delay != 0 {
			callbackMs = d.nowMs() + (uint64(delay)*100+999)/1000
			haveCallback = true
		}
		if d.channelParametersSet == 0 {
			if d.status == statusDemodSuccess || d.status == statusFFTSuccess {
				d.getFrontend()
				d.channelParametersSet = 1
			}
		}
		if d.status == statusTuneFailed || d.status == statusLocked || d.status == statusDataLocked {
			active = d.tuneState != demodStop
		}
		if active && !haveCallback {
			active = false
		}
		if active {
			now := d.nowMs()
			var wait uint64
			if callbackMs > now {
				wait = callbackMs - now
			}
			if wait < 10 {
				wait = 10
			}
			d.msleep(uint(wait))
		}
		if d.err != nil {
			return d.err
		}
		if active && d.nowMs() > giveUp {
			return fmt.Errorf("DiB8000: 選局が 5000 ms で終わらなかった (状態 %d)", d.tuneState)
		}
	}

	return d.dibSetOutputMode(d.cfgOutputMode)
}

// ---- 状態読み出し ----

func interpolateValue(value uint32, segments []dibLinearSegment) uint32 {
	if value >= segments[0].x {
		return uint32(segments[0].y)
	}
	if value < segments[len(segments)-1].x {
		return uint32(segments[len(segments)-1].y)
	}
	i := 1
	for ; i < len(segments)-1; i++ {
		if value == segments[i].x {
			return uint32(segments[i].y)
		}
		if value > segments[i].x {
			break
		}
	}
	dy := segments[i-1].y - segments[i].y
	dx := segments[i-1].x - segments[i].x
	tmp := uint64(value - segments[i].x)
	tmp *= uint64(int64(dy))
	tmp /= uint64(dx)
	return uint32(int32(segments[i].y) + int32(tmp))
}

func shl32(value, count uint32) uint32 {
	return value << (count & 31)
}

func (d *torneDib) getSnr() uint32 {
	val := d.dibReadWord(542)
	n := uint32(val>>6) & 0xFF
	exp := uint32(val & 0x3F)
	if exp&0x20 != 0 {
		exp -= 0x40
	}
	n = shl32(n, exp+16)
	val = d.dibReadWord(543)
	s := uint32(val>>6) & 0xFF
	exp = uint32(val & 0x3F)
	if exp&0x20 != 0 {
		exp -= 0x40
	}
	s = shl32(s, exp+16)
	if n > 0 {
		t := (s / n) << 16
		return t + ((s<<16)-n*t)/n
	}
	return 0xFFFFFFFF
}

// dbX100 は 10*log10(x) を 0.01 dB 単位で返す (x >= 1)。
func dbX100(x uint32) int {
	if x == 0 {
		return 0
	}
	var intPart uint32
	for (x >> intPart) > 1 {
		intPart++
	}
	var mant uint32
	if intPart >= 31 {
		mant = x >> (intPart - 31)
	} else {
		mant = x << (31 - intPart)
	}
	v := uint64(mant)
	var frac uint64
	for k := 0; k < 16; k++ {
		v = (v * v) >> 31
		frac <<= 1
		if v >= (uint64(1) << 32) {
			frac |= 1
			v >>= 1
		}
	}
	log2Fp := (uint64(intPart) << 16) | frac
	return int(((log2Fp * 30103) / 100) >> 16)
}

// TorneDibStatus はロック状態と信号の目安。
type TorneDibStatus struct {
	Locked         bool
	Status         int
	HasCnr         bool
	CnrX100        int
	HasStrength    bool
	StrengthDbmX1000 int
}

func (d *torneDib) torneDibStatus() (TorneDibStatus, error) {
	d.err = nil
	stat := d.readStatusBits()
	var st TorneDibStatus
	st.Status = stat
	st.Locked = stat&feHasLock != 0
	strength := uint16(65535 - d.dibReadWord(390))
	db := int(interpolateValue(uint32(strength), strengthToDbTable)) - 131000
	st.StrengthDbmX1000 = db
	st.HasStrength = true
	if st.Locked {
		snr := d.getSnr() >> 16
		if snr != 0 {
			st.CnrX100 = dbX100(snr)
		}
		st.HasCnr = true
	}
	return st, d.err
}

// ---- 公開 API ----

// TorneDibInit は DiB8096 を同定・初期化し、TS 出力を
// 設定済みモード (パラレル・ゲート) にする。前提として
// TorneClocks / TorneI2CInit / TorneResetDemod が済んでいる
// こと。
func TorneDibInit(w *Window) (*torneDib, error) {
	d := &torneDib{
		w:             w,
		started:       time.Now(),
		cfgOutputMode: cfgOutputMode,
		cfgGPIODir:    cfgGPIODir,
		cfgGPIOVal:    cfgGPIOVal,
	}
	// 列挙: アドレスの確定と高速インタフェースの据え置き
	if _, err := FZI2CBusTransfer(w, dibI2CAddress, []byte{0x05, 0x07, 0x00, 0x03}, 0); err != nil {
		return nil, fmt.Errorf("DiB 列挙: %w", err)
	}
	if err := d.dibInitialize(); err != nil {
		return nil, err
	}
	if err := d.registerTuner(); err != nil {
		return nil, err
	}
	d.dibWakeup()
	d.tunWakeup()
	d.asleep = false
	if err := d.dibSetOutputMode(d.cfgOutputMode); err != nil {
		return nil, err
	}
	return d, d.err
}

// TorneDibTune は 6 MHz の ISDB-T チャンネル (中心周波数
// Hz) へ選局し、ロックしたかを返す。
func TorneDibTune(d *torneDib, frequencyHz uint32) (bool, error) {
	d.err = nil
	if frequencyHz < 45000000 || frequencyHz > 860000000 {
		return false, fmt.Errorf("DiB8096: %d Hz は範囲外", frequencyHz)
	}
	if d.asleep {
		d.dibWakeup()
		d.tunWakeup()
		d.asleep = false
	}
	d.c = dibChannel{}
	d.c.deliverySystem = systemISDBT
	d.c.transmissionMode = transmissionAuto
	d.c.guardInterval = guardAuto
	d.c.inversion = inversionAuto
	d.c.isdbtLayerEnabled = 7
	for i := 0; i < 3; i++ {
		d.c.layer[i].fec = fecAuto
		d.c.layer[i].modulation = modulationQAMAuto
	}
	d.c.frequency = frequencyHz
	if err := d.dibSetFrontend(); err != nil {
		return false, err
	}
	locked := d.status == statusLocked || d.status == statusDataLocked
	return locked, d.err
}

// TorneDibReadStatus は現在のロック状態を読む。
func TorneDibReadStatus(d *torneDib) (TorneDibStatus, error) {
	return d.torneDibStatus()
}

// TorneDibSetOutput は TS 出力モードを切り替える
// (outmodeHighZ / outmodeParallelGated)。
func TorneDibSetOutput(d *torneDib, mode int) error {
	d.err = nil
	d.cfgOutputMode = mode
	return d.dibSetOutputMode(mode)
}
