// SPDX-License-Identifier: MIT
// Copyright (c) 2026 musemugi1980

package mb86

import (
	"errors"
	"fmt"
	"time"
)

// torne の DiB8096 (DiB8000 復調器 + DiB0090 チューナー) の
// 制御。px4_drv の driver/common/torne/torne_dib.c (coax の
// Go 実装と Linux の dib8000 / dib0090 / dibx000_common の
// 移植) を Go へ写したもの。関数名とレジスター番号 (10 進) は
// 原典に合わせ、13 セグメント ISDB-T・6 MHz のみを対象とする。
// I2C は SoC のコントローラ直接駆動 (FZI2CBusTransfer) で、
// 復調器は 7 ビットアドレス 0x09、チューナーは 0x60。
// 原典のアドレスは 8 ビット表記 (復調器 0x12、チューナー
// 0xC0) で、ゲート制御の値もその表記のまま使う。

const (
	dibI2CAddress  = 0x09 // 復調器 (原典の 0x12 は 8 ビット表記)
	dibTunerAddr7  = 0x60 // チューナー (原典の 0xC0)
	dibTunerAddr8  = 0xC0
	dibDeviceENODEV = -19
)

var errDibNoDev = errors.New("DiB: 該当デバイスがない")

// バンド (dibx000_common.h)。
const (
	bandLBand = 0x01
	bandUHF   = 0x02
	bandVHF   = 0x04
	bandSBand = 0x08
	bandFM    = 0x10
	bandCBand = 0x20
)

// 出力モード (dib8000)。
const (
	outmodeHighZ         = 0
	outmodeParallelGated = 1
	outmodeParallelCont  = 2
	outmodeDiversity     = 4
	outmodeFIFO          = 5
	outmodeAnalogADC     = 6
	outmodeSerial        = 7
)

// ADC 状態。
const (
	adcSlowOn = iota
	adcSlowOff
	adcOn
	adcOff
	adcVBGEnable
	adcVBGDisable
)

// チューナーの状態機械。
const (
	tunerStart = 10
	tunerStep0 = 11
	tunerStep1 = 12
	tunerStep2 = 13
	tunerStep3 = 14
	tunerStep4 = 15
	tunerStep5 = 16
	tunerStep6 = 17
	tunerStep7 = 18
	tunerStop  = 19
)

// AGC の状態機械。
const (
	agcStart = 20
	agcStep0 = 21
	agcStep1 = 22
	agcStep2 = 23
	agcStep3 = 24
	agcStep4 = 25
	agcStop  = 26
)

// 復調器の状態機械。
const (
	demodStart       = 30
	demodStep1       = 31
	demodStep2       = 32
	demodStep3       = 33
	demodStep4       = 34
	demodStep5       = 35
	demodStep6       = 36
	demodStep7       = 37
	demodStep8       = 38
	demodStep9       = 39
	demodStep10      = 40
	demodStep11      = 41
	demodSearchNext  = 51
	demodStepLocked  = 52
	demodStop        = 53
)

// 選局の状態値。
const (
	statusTuneFailed      = 0
	statusTuneTimedOut    = -1
	statusTuneTimeTooShort = -2
	statusTunePending     = -3
	statusStdSuccess      = -4
	statusFFTSuccess      = -5
	statusDemodSuccess    = -6
	statusLocked          = -7
	statusDataLocked      = -8
)

const callbackTimeNever = 0xFFFFFFFF

// TIMF 操作。
const (
	timfSet = iota
	timfGet
	timfUpdate
)

// 自動探索の状態。
const (
	autosearchStart         = 0
	autosearchSearchingFFT  = 1
	autosearchSearchingGuard = 2
	autosearchDone          = 100
)

// 電源モード。
const (
	powerAll = iota
	powerInterfaceOnly
)

// ループ調整の段階。
const (
	loopTune1 = iota
	loopTune2
)

// 変調・符号化率・伝送モード・ガード (linux/dvb/frontend.h)。
const (
	modulationQPSK    = 0
	modulationQAM16   = 1
	modulationQAM32   = 2
	modulationQAM64   = 3
	modulationQAMAuto = 6
	modulationDQPSK   = 12
)
const (
	fecNone = 0
	fec1_2  = 1
	fec2_3  = 2
	fec3_4  = 3
	fec4_5  = 4
	fec5_6  = 5
	fec6_7  = 6
	fec7_8  = 7
	fecAuto = 9
)
const (
	transmission2K   = 0
	transmission8K   = 1
	transmissionAuto = 2
	transmission4K   = 3
)
const (
	guard1_32 = 0
	guard1_16 = 1
	guard1_8  = 2
	guard1_4  = 3
	guardAuto = 4
)
const (
	inversionAuto  = 2
	systemISDBT    = 8
	interfaceTuner = 0
)

// FE_HAS_* (状態読み出し)。
const (
	feHasSignal  = 0x01
	feHasCarrier = 0x02
	feHasViterbi = 0x04
	feHasSync    = 0x08
	feHasLock    = 0x10
)

// 構成定数 (torne_dib_tables_gen.h の DIB8000_CFG_* / DIB0090_CFG_*)。
const (
	cfgOutputMPEG2In188Bytes = true
	cfgTunerIsBaseband       = true
	cfgGPIODir               = 0xFFFF
	cfgGPIOVal               = 0x0
	cfgGPIOPWMPos            = 0xFFFF
	cfgPWMFreqDiv            = 0
	cfgHostbusDiversity      = true
	cfgDivCfg                = 0x31
	cfgOutputMode            = 1
	cfgDrives                = 0x2D98
	cfgDiversityDelay        = 48
	cfgRefclksel             = 3

	cfgClkoutToBamse    = 1
	cfgAnalogOutput     = 1
	cfgUsePWMAGC        = 1
	cfgClkoutDrive      = 1
	cfgFreqOffsetKHzUHF = -63
	cfgFreqOffsetKHzVHF = -143
	cfgFRefClockRatio   = 6
	cfgIO_PLLBypass     = 1
	cfgIO_PLLRange      = 1
	cfgIO_PLLPrediv     = 1
	cfgIO_PLLLoopdiv    = 20
	cfgIOAdcClockRatio  = 8
	cfgIO_PLLIntLoopFilt = 0
	cfgIOClockKHz       = 12000
	cfgWbdVHFOffset     = 0
	cfgWbdCBandOffset   = 0
	cfgForceCrystalMode = 0
)

type dibLayer struct {
	fec           int
	modulation    int
	interleaving  uint8
	segmentCount  uint8
}

type dibChannel struct {
	deliverySystem    int
	frequency         uint32 // Hz
	bandwidthHz       uint32
	inversion         int
	transmissionMode  int
	guardInterval     int
	isdbtPartial      uint8
	isdbtSbMode       uint8
	isdbtLayerEnabled uint8
	layer             [3]dibLayer
}

type dibAgcSplit struct {
	min, max, minThres, maxThres uint16
}

type dibAgcConfig struct {
	bandCaps           uint8
	setup              uint16
	invGain            uint16
	timeStabiliz       uint16
	alphaLevel         uint8
	thlock             uint16
	wbdInv             uint8
	wbdRef             uint16
	wbdSel             uint8
	wbdAlpha           uint8
	agc1Max, agc1Min   uint16
	agc2Max, agc2Min   uint16
	agc1Pt1, agc1Pt2, agc1Pt3     uint8
	agc1Slope1, agc1Slope2        uint8
	agc2Pt1, agc2Pt2              uint8
	agc2Slope1, agc2Slope2        uint8
	alphaMant, alphaExp           uint8
	betaMant, betaExp             uint8
	performAgcSoftsplit           uint8
	split                         dibAgcSplit
}

var dib8090AgcConfig = []dibAgcConfig{
	{bandCaps: 0xF, setup: 10346, invGain: 787, timeStabiliz: 10, alphaLevel: 0, thlock: 118,
		wbdInv: 0, wbdRef: 3530, wbdSel: 1, wbdAlpha: 5,
		agc1Max: 65535, agc1Min: 0, agc2Max: 65535, agc2Min: 0,
		agc1Pt1: 0, agc1Pt2: 32, agc1Pt3: 114, agc1Slope1: 143, agc1Slope2: 144,
		agc2Pt1: 114, agc2Pt2: 227, agc2Slope1: 116, agc2Slope2: 117,
		alphaMant: 28, alphaExp: 26, betaMant: 31, betaExp: 51, performAgcSoftsplit: 0},
	{bandCaps: 0x20, setup: 10346, invGain: 787, timeStabiliz: 10, alphaLevel: 0, thlock: 118,
		wbdInv: 0, wbdRef: 3530, wbdSel: 1, wbdAlpha: 5,
		agc1Max: 0, agc1Min: 0, agc2Max: 65535, agc2Min: 0,
		agc1Pt1: 0, agc1Pt2: 32, agc1Pt3: 114, agc1Slope1: 143, agc1Slope2: 144,
		agc2Pt1: 114, agc2Pt2: 227, agc2Slope1: 116, agc2Slope2: 117,
		alphaMant: 28, alphaExp: 26, betaMant: 31, betaExp: 51, performAgcSoftsplit: 0},
}

type dibBandwidthConfig struct {
	internal      uint32
	sampling      uint32
	pllPrediv     uint8
	pllRatio      uint8
	pllRange      uint8
	pllReset      uint8
	pllBypass     uint8
	enableRefdiv  uint8
	bypclkDiv     uint8
	ioClkEnCore   uint8
	adcClkSrc     uint8
	modulo        uint8
	sadCfg        uint16
	ifreq         uint32
	timf          uint32
	xtalHz        uint32
}

var dib8090PllConfig12MHz = dibBandwidthConfig{
	internal: 54000, sampling: 13500, pllPrediv: 1, pllRatio: 18, pllRange: 3,
	pllReset: 1, pllBypass: 0, enableRefdiv: 0, bypclkDiv: 0, ioClkEnCore: 1,
	adcClkSrc: 1, modulo: 2, sadCfg: 53847, ifreq: 0, timf: 20199727, xtalHz: 12000000,
}

type dibLinearSegment struct {
	x uint32
	y int32
}

type dibWbdSlope struct {
	maxFreq    uint16
	slopeCold  uint16
	offsetCold uint16
	slopeHot   uint16
	offsetHot  uint16
	wbdGain    uint8
}

type dibTuningEntry struct {
	maxFreq     uint32
	switchTrim  uint8
	lnaTune     uint8
	lnaBias     uint16
	v2i         uint16
	mix         uint16
	load        uint16
	tunerEnable uint16
}

type dibPllEntry struct {
	maxFreq   uint32
	vcoBand   uint8
	hfdivCode uint8
	hfdiv     uint8
	topresc   uint8
}

type dibDcCalibration struct {
	addr   uint8
	offset uint8
	pga    uint8
	bb1    uint16
	i      uint8
}

type dibMaster struct {
	baseRegister      uint16
	selectedInterface uint16
	gate              uint8 // 開いているゲートの 8 ビットアドレス、閉じているとき 0
}

// torneDib は DiB8096 の状態一式 (原典の struct torne_dib)。
type torneDib struct {
	w       *Window
	err     error // 操作の最初のバスエラー。以後のアクセスは飛ばす
	c       dibChannel
	asleep  bool
	started time.Time

	// 復調器
	masterBase       uint16
	masterSelected   uint16
	masterGate       uint8
	wbdRef           uint16
	currentBand      uint8
	currentAgc       *dibAgcConfig
	timf             uint32
	timfDefault      uint32
	differentialConstellation uint8
	diversityOnoff   int
	revision         uint16
	isdbtCfgLoaded   uint8
	tuneState        int
	status           int32
	currentDemodBw   uint16
	segMask          uint16
	segDiffMask      uint16
	mode             uint16
	layerBNbSeg      uint8
	layerCNbSeg      uint8
	channelParametersSet int
	autosearchState  int
	foundNfft        int
	foundGuard       int
	symbolDuration   uint8
	timeoutMs        uint64
	longestIntlLayer uint8
	outputMode       int
	cfgGPIODir       uint16
	cfgGPIOVal       uint16
	cfgOutputMode    int

	// チューナー
	tCurrentBand    uint8
	tTuneState      int
	tCurrentRf      uint32 // kHz
	tWbdOffset      uint16
	tWbdTarget      int16
	tRfGainLimit    int16
	tCurrentGain    int16
	tAgcStep        uint8
	tAgcFreeze      uint8
	tGain           [2]uint16
	tGainReg        [4]uint16
	tRfRamp         []uint16
	tBbRamp         []uint16
	tBb1Def         uint16
	tRfLtDef        uint16
	tStep           int8
	tAdcDiff        int16
	tMinAdcDiff     int16
	tCaptrim        int8
	tFcaptrim       int8
	tDc             []dibDcCalibration
	tDcNext         int
	tBb6, tBb7      uint16
	tCurrentTuneTable *dibTuningEntry
	tCurrentPllTable  *dibPllEntry
	tTunerIsTuned   uint8
	tIdVersion      uint8
	tIdProduct      uint8
	tIdP1g          uint8
	tIdInSoc        uint8
	tRfRequest      uint32
	tCurrentStandard uint8
	tCalibrate      uint8
	tRest           uint32
	tBias           uint16
	tTemperature    int16
	tWbdCalibrationGain uint8
	tCurrentWbdTable []dibWbdSlope
	tWbdmux         uint16
}

func (d *torneDib) record(err error) {
	if err != nil && d.err == nil {
		d.err = err
	}
}

func (d *torneDib) msleep(ms uint) {
	time.Sleep(time.Duration(ms) * time.Millisecond)
}

func (d *torneDib) nowMs() uint64 {
	return uint64(time.Since(d.started) / time.Millisecond)
}

func bandOfFrequency(khz uint32) uint8 {
	switch {
	case khz <= 170000:
		return bandCBand
	case khz <= 250000:
		return bandVHF
	case khz <= 863000:
		return bandUHF
	case khz <= 2000000:
		return bandLBand
	}
	return bandSBand
}

func fls8(v uint8) uint32 {
	var n uint32
	for v != 0 {
		n++
		v >>= 1
	}
	return n
}

// ---- 復調器のレジスターアクセス ----

func (d *torneDib) dibReadWord(reg uint16) uint16 {
	if d.err != nil {
		return 0
	}
	r, err := FZI2CBusTransfer(d.w, dibI2CAddress, []byte{byte(reg >> 8), byte(reg)}, 2)
	if err != nil {
		d.record(fmt.Errorf("DiB8000 レジスター %d の読み: %w", reg, err))
		return 0
	}
	return uint16(r[0])<<8 | uint16(r[1])
}

func (d *torneDib) dibWriteWord(reg, value uint16) {
	if d.err != nil {
		return
	}
	_, err := FZI2CBusTransfer(d.w, dibI2CAddress, []byte{byte(reg >> 8), byte(reg), byte(value >> 8), byte(value)}, 0)
	if err != nil {
		d.record(fmt.Errorf("DiB8000 レジスター %d の書き: %w", reg, err))
	}
}

func (d *torneDib) dibModifyWord(reg, keep, set uint16) {
	if d.err != nil {
		return
	}
	d.dibWriteWord(reg, (d.dibReadWord(reg)&keep)|set)
}

func (d *torneDib) dibRead32(reg uint16) uint32 {
	high := d.dibReadWord(reg)
	low := d.dibReadWord(reg + 1)
	return uint32(high)<<16 | uint32(low)
}

// ---- I2C マスターゲート (dibx000) ----

func gateControl(address7 uint8, open bool) uint16 {
	var value uint16
	if open {
		value = uint16(address7) << 8
	} else {
		value = 1 << 7
	}
	return value << 1
}

func (d *torneDib) masterInitialize() {
	d.masterBase = 1024
	d.dibWriteWord(d.masterBase+1, gateControl(0, false))
	d.masterGate = 0
}

func (d *torneDib) masterSelectInterface(intf uint16) {
	if d.masterSelected != intf {
		d.masterSelected = intf
		d.dibWriteWord(d.masterBase+4, intf)
	}
}

func (d *torneDib) masterReset() {
	d.dibWriteWord(d.masterBase+1, gateControl(0, false))
	d.masterGate = 0
	d.masterSelected = 0xFF
	d.masterSelectInterface(interfaceTuner)
}

// チューナー宛の通信は、復調器がゲートを開いてからホストの
// バスへ直接出す。
func (d *torneDib) tunerGate(address uint8) error {
	if d.masterGate != address {
		d.masterSelectInterface(interfaceTuner)
		d.dibWriteWord(d.masterBase+1, gateControl(address>>1, true))
		if d.err != nil {
			return d.err
		}
		d.masterGate = address
	}
	return nil
}

// ---- 復調器: 出力・電源・ADC・PLL・GPIO ----

func (d *torneDib) fftToMode() uint16 {
	switch d.c.transmissionMode {
	case transmission2K:
		return 1
	case transmission4K:
		return 2
	default:
		return 3
	}
}

func (d *torneDib) setAcquisitionMode() {
	nud := d.dibReadWord(298)
	nud |= 1<<3 | 1<<0
	d.dibWriteWord(298, nud)
}

func (d *torneDib) dibSetOutputMode(mode int) error {
	var outreg uint16 = 0
	fifoThreshold := uint16(1792)
	sram := uint16(0x0205)
	d.outputMode = mode
	smoMode := (d.dibReadWord(299) & 0x0050) | 1<<1

	switch mode {
	case outmodeParallelGated:
		outreg = 1 << 10
	case outmodeParallelCont:
		outreg = 1<<10 | 1<<6
	case outmodeSerial:
		outreg = 1<<10 | 2<<6 | 0<<1
	case outmodeDiversity:
		if cfgHostbusDiversity {
			outreg = 1<<10 | 4<<6
			sram &^= 0x0200
		} else {
			sram |= 0x0C00
		}
	case outmodeFIFO:
		smoMode |= 3 << 1
		fifoThreshold = 512
		outreg = 1<<10 | 5<<6
	case outmodeHighZ:
		outreg = 0
	case outmodeAnalogADC:
		outreg = 1<<10 | 3<<6
		d.setAcquisitionMode()
	default:
		return fmt.Errorf("DiB8000: 出力モード %d は扱わない", mode)
	}

	if cfgOutputMPEG2In188Bytes {
		smoMode |= 1 << 5
	}
	d.dibWriteWord(299, smoMode)
	d.dibWriteWord(300, fifoThreshold)
	d.dibWriteWord(1286, outreg)
	d.dibWriteWord(1291, sram)
	return d.err
}

func (d *torneDib) setDiversityIn(onoff int) {
	syncWait := d.dibReadWord(273) & 0xFFF0
	if d.differentialConstellation == 0 {
		d.dibWriteWord(272, 1<<9)
		d.dibWriteWord(273, syncWait|1<<2|2)
	} else {
		d.dibWriteWord(272, 0)
		d.dibWriteWord(273, syncWait)
	}
	d.diversityOnoff = onoff
	switch onoff {
	case 0:
		d.dibWriteWord(270, 1)
		d.dibWriteWord(271, 0)
	case 1:
		d.dibWriteWord(270, 6)
		d.dibWriteWord(271, 6)
	case 2:
		d.dibWriteWord(270, 0)
		d.dibWriteWord(271, 1)
	}
	if d.revision == 0x8002 {
		tmp := d.dibReadWord(903)
		d.dibWriteWord(903, tmp&^(1<<3))
		d.msleep(30)
		d.dibWriteWord(903, tmp|1<<3)
	}
}

func (d *torneDib) setPowerMode(mode int) {
	reg774 := uint16(0x3FFF)
	reg775 := uint16(0xFFFF)
	reg776 := uint16(0xFFFF)
	reg900 := (d.dibReadWord(900) & 0xFFFC) | 0x3
	reg1280 := (d.dibReadWord(1280) & 0x00FF) | 0xFF00
	switch mode {
	case powerAll:
		reg774 = 0
		reg775 = 0
		reg776 = 0
		reg900 &^= 0x3
		reg1280 &= 0x00FF
	case powerInterfaceOnly:
		reg1280 &= 0x00FF
	}
	d.dibWriteWord(774, reg774)
	d.dibWriteWord(775, reg775)
	d.dibWriteWord(776, reg776)
	d.dibWriteWord(900, reg900)
	d.dibWriteWord(1280, reg1280)
}

func (d *torneDib) setAdcState(no int) {
	reg907 := d.dibReadWord(907)
	reg908 := d.dibReadWord(908)
	switch no {
	case adcSlowOn:
		reg908 |= 1<<1 | 1<<0
		d.dibWriteWord(908, reg908)
		reg908 &^= 1 << 1
	case adcSlowOff:
		reg908 |= 1<<1 | 1<<0
	case adcOn:
		reg907 &= 0x0FFF
		reg908 &= 0x0003
	case adcOff:
		reg907 = 1<<13 | 1<<12
		reg908 = 1<<6 | 1<<5 | 1<<4 | 1<<3 | 1<<1
	case adcVBGEnable:
		reg907 &^= 1 << 15
	case adcVBGDisable:
		reg907 |= 1 << 15
	}
	d.dibWriteWord(907, reg907)
	d.dibWriteWord(908, reg908)
}

// ADC が見る電力。mode が立っていれば 1/256 dB 単位。
func (d *torneDib) dibGetAdcPower(mode uint8) int32 {
	val := int32(d.dibRead32(384))
	if mode != 0 {
		tmp := uint32(val)
		var exp uint32
		for tmp >>= 1; tmp != 0; tmp >>= 1 {
			exp++
		}
		mant := uint32(int64(val) * 1000 / int64(uint64(1)<<exp))
		ix := int(uint8((mant - 1000) / 100))
		if ix >= len(lut1000lnMant) {
			ix = len(lut1000lnMant) - 1
		}
		val = lut1000lnMant[ix] + 693*(int32(exp)-20) - 6908
		val = val * 256 / 1000
	}
	return val
}

func (d *torneDib) pwmAgcReset() {
	d.setAdcState(adcOn)
	d.record(d.setAgcConfig(bandOfFrequency(d.c.frequency / 1000)))
}

// setBandwidth は帯域引数を使わない (原典どおり)。
func (d *torneDib) setBandwidth(_ uint32) {
	timf := d.timf
	if d.timf == 0 {
		timf = d.timfDefault
	}
	d.dibWriteWord(29, uint16((timf>>16)&0xFFFF))
	d.dibWriteWord(30, uint16(timf&0xFFFF))
}

func (d *torneDib) sadCalibrate() {
	d.dibWriteWord(923, 0<<1|0<<0)
	d.dibWriteWord(924, 776)
	d.dibWriteWord(923, 1<<0)
	d.dibWriteWord(923, 0<<0)
	d.msleep(1)
}

func (d *torneDib) setWbdRef(value uint16) {
	if value > 4095 {
		value = 4095
	}
	d.wbdRef = value
	d.dibWriteWord(106, value)
}

func (d *torneDib) resetPllCommon(bw *dibBandwidthConfig) {
	d.dibWriteWord(23, uint16(((bw.internal*1000)>>16)&0xFFFF))
	d.dibWriteWord(24, uint16((bw.internal*1000)&0xFFFF))
	d.dibWriteWord(27, uint16((bw.ifreq>>16)&0x01FF))
	d.dibWriteWord(28, uint16(bw.ifreq&0xFFFF))
	d.dibWriteWord(26, uint16((bw.ifreq>>25)&0x0003))
	d.dibWriteWord(922, bw.sadCfg)
}

func (d *torneDib) resetPll() {
	pll := &dib8090PllConfig12MHz
	d.dibWriteWord(901, uint16(pll.pllPrediv)<<8|uint16(pll.pllRatio)<<0)
	clkCfg1 := uint16(1<<10 | 0<<9 | uint16(pll.ioClkEnCore)<<8 | uint16(pll.bypclkDiv)<<5 |
		uint16(pll.enableRefdiv)<<4 | 1<<3 | uint16(pll.pllRange)<<1 | uint16(pll.pllReset)<<0)
	d.dibWriteWord(902, clkCfg1)
	clkCfg1 = (clkCfg1 & 0xFFF7) | uint16(pll.pllBypass)<<3
	d.dibWriteWord(902, clkCfg1)
	if pll.adcClkSrc == 0 {
		d.dibWriteWord(904, uint16(0<<15|0<<12|0<<10|uint16(pll.modulo)<<8|uint16(pll.adcClkSrc)<<7|0<<1))
	} else if cfgRefclksel != 0 {
		d.dibWriteWord(904, uint16(0<<15|1<<12|uint16(cfgRefclksel&0x3)<<10|uint16(pll.modulo)<<8|uint16(pll.adcClkSrc)<<7|0<<1))
	} else {
		d.dibWriteWord(904, uint16(0<<15|1<<12|3<<10|uint16(pll.modulo)<<8|uint16(pll.adcClkSrc)<<7|0<<1))
	}
	d.resetPllCommon(pll)
}

// updatePll は比率の更新だけが届く (DiB8000 用)。
func (d *torneDib) updatePll(pll *dibBandwidthConfig, _ uint32, ratio uint8) {
	reg1856 := d.dibReadWord(1856)
	prediv := uint8(reg1856 & 0x3F)
	loopdiv := uint8((reg1856 >> 6) & 0x3F)
	if pll == nil || (pll.pllPrediv == prediv && pll.pllRatio == loopdiv) {
		return
	}
	if ratio != 0 {
		d.dibWriteWord(901, uint16(dib8090PllConfig12MHz.pllPrediv)<<8|uint16(ratio)<<0)
	}
}

func (d *torneDib) resetGpio() {
	d.dibWriteWord(1029, cfgGPIODir)
	d.dibWriteWord(1030, cfgGPIOVal)
	d.dibWriteWord(1032, cfgGPIOPWMPos)
	d.dibWriteWord(1037, cfgPWMFreqDiv)
}

// dibSetGpio: dir 0 は出力。
func (d *torneDib) dibSetGpio(num, dir, value uint8) {
	d.cfgGPIODir = d.dibReadWord(1029)
	d.cfgGPIODir &^= 1 << num
	d.cfgGPIODir |= uint16(dir&0x1) << num
	d.dibWriteWord(1029, d.cfgGPIODir)
	d.cfgGPIOVal = d.dibReadWord(1030)
	d.cfgGPIOVal &^= 1 << num
	d.cfgGPIOVal |= uint16(value&0x01) << num
	d.dibWriteWord(1030, d.cfgGPIOVal)
}

// ベンダーレジスターは電源投入直後の最初の読みが化けることが
// あるため 2 回読む。
func (d *torneDib) dibIdentify() (uint16, error) {
	d.dibReadWord(896)
	value := d.dibReadWord(896)
	if value != 0x01B3 {
		if d.err != nil {
			return 0, d.err
		}
		return 0, fmt.Errorf("DiB8000: ベンダー ID が違う (%#04x)", value)
	}
	value = d.dibReadWord(897)
	if d.err != nil {
		return 0, d.err
	}
	switch value {
	case 0x8000, 0x8001, 0x8002, 0x8090:
		return value, nil
	}
	return 0, fmt.Errorf("DiB8000: デバイス ID が違う (%#04x)", value)
}

func (d *torneDib) readUncBlocks() uint32 {
	return uint32(d.dibReadWord(565))
}

func (d *torneDib) dibReset() error {
	revision, err := d.dibIdentify()
	if err != nil {
		return err
	}
	d.revision = revision
	if d.revision == 0x8090 {
		return fmt.Errorf("DiB8096P (デバイス ID 0x8090) は対象外")
	}
	d.dibWriteWord(1287, 0x0003)
	d.masterReset()
	d.setPowerMode(powerAll)
	d.setAdcState(adcOff)
	d.dibWriteWord(770, 0xFFFF)
	d.dibWriteWord(771, 0xFFFF)
	d.dibWriteWord(772, 0xFFFC)
	d.dibWriteWord(898, 0x000C)
	d.dibWriteWord(1280, 0x004D)
	d.dibWriteWord(1281, 0x000C)
	d.dibWriteWord(770, 0x0000)
	d.dibWriteWord(771, 0x0000)
	d.dibWriteWord(772, 0x0000)
	d.dibWriteWord(898, 0x0004)
	d.dibWriteWord(1280, 0x0000)
	d.dibWriteWord(1281, 0x0000)
	if cfgDrives != 0 {
		d.dibWriteWord(906, cfgDrives)
	} else {
		d.dibWriteWord(906, 0x2D98)
	}
	d.resetPll()
	d.dibWriteWord(898, 0x0004)
	d.resetGpio()
	if err := d.dibSetOutputMode(outmodeHighZ); err != nil {
		return err
	}
	d.currentAgc = nil
	if dib8090PllConfig12MHz.ifreq == 0 {
		d.dibWriteWord(40, 0x0755)
	} else {
		d.dibWriteWord(40, 0x1F55)
	}
	defaults := dib8000Defaults
	for {
		count := defaults[0]
		if count == 0 {
			break
		}
		reg := defaults[1]
		defaults = defaults[2:]
		for ; count > 0; count-- {
			d.dibWriteWord(reg, defaults[0])
			defaults = defaults[1:]
			reg++
		}
	}
	d.isdbtCfgLoaded = 0
	if d.revision != 8090 && cfgDivCfg != 0 {
		d.dibWriteWord(903, cfgDivCfg)
	}
	d.dibModifyWord(1285, ^uint16(1<<1), 0)
	d.setBandwidth(6000)
	d.setAdcState(adcSlowOn)
	d.sadCalibrate()
	d.setAdcState(adcSlowOff)
	d.dibModifyWord(285, ^uint16(0x60), 3<<5)
	d.setPowerMode(powerInterfaceOnly)
	d.readUncBlocks()
	return d.err
}

func (d *torneDib) restartAgc() {
	d.dibWriteWord(770, 0x0A00)
	d.dibWriteWord(770, 0x0000)
}

func (d *torneDib) setAgcConfig(band uint8) error {
	var agc *dibAgcConfig
	if d.currentBand == band && d.currentAgc != nil {
		return nil
	}
	d.currentBand = band
	for i := range dib8090AgcConfig {
		if dib8090AgcConfig[i].bandCaps&band != 0 {
			agc = &dib8090AgcConfig[i]
			break
		}
	}
	if agc == nil {
		return fmt.Errorf("DiB8000: バンド %#02x の AGC 設定がない", band)
	}
	d.currentAgc = agc
	d.dibWriteWord(76, agc.setup)
	d.dibWriteWord(77, agc.invGain)
	d.dibWriteWord(78, agc.timeStabiliz)
	d.dibWriteWord(101, uint16(agc.alphaLevel)<<12|agc.thlock)
	d.dibWriteWord(102, uint16(agc.alphaMant)<<5|uint16(agc.alphaExp))
	d.dibWriteWord(103, uint16(agc.betaMant)<<6|uint16(agc.betaExp))
	if d.wbdRef != 0 {
		d.dibWriteWord(106, d.wbdRef)
	} else {
		d.dibWriteWord(106, agc.wbdRef)
	}
	d.dibWriteWord(107, uint16(agc.wbdAlpha)<<9|uint16(agc.performAgcSoftsplit)<<8)
	d.dibWriteWord(108, agc.agc1Max)
	d.dibWriteWord(109, agc.agc1Min)
	d.dibWriteWord(110, agc.agc2Max)
	d.dibWriteWord(111, agc.agc2Min)
	d.dibWriteWord(112, uint16(agc.agc1Pt1)<<8|uint16(agc.agc1Pt2))
	d.dibWriteWord(113, uint16(agc.agc1Slope1)<<8|uint16(agc.agc1Slope2))
	d.dibWriteWord(114, uint16(agc.agc2Pt1)<<8|uint16(agc.agc2Pt2))
	d.dibWriteWord(115, uint16(agc.agc2Slope1)<<8|uint16(agc.agc2Slope2))
	d.dibWriteWord(75, uint16(agc.agc1Pt3))
	d.dibModifyWord(923, 0xFFE3, uint16(agc.wbdInv)<<4|uint16(agc.wbdSel)<<2)
	return nil
}

func (d *torneDib) agcSoftSplit() int {
	agc := d.currentAgc
	if agc == nil || agc.performAgcSoftsplit == 0 || agc.split.max == 0 {
		return 0
	}
	global := d.dibReadWord(390)
	var splitOffset uint16
	if global > agc.split.minThres {
		splitOffset = agc.split.min
	} else if global < agc.split.maxThres {
		splitOffset = agc.split.max
	} else {
		splitOffset = uint16(int(agc.split.max) * (int(global) - int(agc.split.minThres)) /
			(int(agc.split.maxThres) - int(agc.split.minThres)))
	}
	d.dibModifyWord(107, 0xFF00, splitOffset)
	return 5000
}

// agcStartup は次の段階までの待ち (0.1 ms 単位) を返す。
func (d *torneDib) agcStartup() int {
	ret := 0
	switch d.tuneState {
	case agcStart:
		d.setAdcState(adcOn)
		if err := d.setAgcConfig(bandOfFrequency(d.c.frequency / 1000)); err != nil {
			d.record(err)
			d.tuneState = agcStop
			d.status = statusTuneFailed
			break
		}
		ret = 70
		d.tuneState = agcStep0
	case agcStep0:
		d.tunDccFreq(1)
		d.restartAgc()
		ret = 50
		d.tuneState = agcStep1
	case agcStep1:
		ret = 70
		d.tuneState = agcStep2
	case agcStep2:
		d.agcSoftSplit()
		d.tunDccFreq(0)
		d.tunSetDcServo(1)
		d.tuneState = agcStop
	default:
		ret = d.agcSoftSplit()
	}
	return ret
}

func (d *torneDib) updateTimf() {
	d.timf = d.dibRead32(435)
	timf := d.timf
	d.dibWriteWord(29, uint16(timf>>16))
	d.dibWriteWord(30, uint16(timf&0xFFFF))
}

func (d *torneDib) ctrlTimf(op int, timf uint32) uint32 {
	switch op {
	case timfSet:
		d.timf = timf
	case timfUpdate:
		d.updateTimf()
	case timfGet:
	}
	d.setBandwidth(6000)
	return d.timf
}

func (d *torneDib) dibWakeup() {
	d.setPowerMode(powerAll)
	d.setAdcState(adcOn)
	d.setAdcState(adcSlowOn)
}

func (d *torneDib) dibSleepChip() error {
	if err := d.dibSetOutputMode(outmodeHighZ); err != nil {
		return err
	}
	d.setPowerMode(powerInterfaceOnly)
	d.setAdcState(adcSlowOff)
	d.setAdcState(adcOff)
	return d.err
}

func (d *torneDib) dibInitialize() error {
	d.timfDefault = dib8090PllConfig12MHz.timf
	if _, err := d.dibIdentify(); err != nil {
		return err
	}
	d.masterInitialize()
	if err := d.dibReset(); err != nil {
		return err
	}
	d.dibModifyWord(285, ^uint16(0x60), 3<<5)
	d.currentDemodBw = 6000
	return d.err
}

// ---- ISDB-T チャンネル設定・自動探索・選局の状態機械 ----

func (d *torneDib) setLayer(layerIndex uint8, maxConstellation int) int {
	layer := &d.c.layer[layerIndex]
	var constellation uint16
	switch layer.modulation {
	case modulationDQPSK:
		constellation = 0
	case modulationQPSK:
		constellation = 1
	case modulationQAM16:
		constellation = 2
	default:
		constellation = 3
	}
	var cr uint16
	switch layer.fec {
	case fec1_2:
		cr = 1
	case fec2_3:
		cr = 2
	case fec3_4:
		cr = 3
	case fec5_6:
		cr = 5
	default:
		cr = 7
	}
	timeIntlv := uint16(fls8(layer.interleaving))
	if timeIntlv > 3 && !(timeIntlv == 4 && d.c.isdbtSbMode == 1) {
		timeIntlv = 0
	}
	d.dibWriteWord(2+uint16(layerIndex),
		constellation<<10|uint16(layer.segmentCount&0xF)<<6|cr<<3|timeIntlv)
	if layer.segmentCount > 0 {
		switch maxConstellation {
		case modulationDQPSK, modulationQPSK:
			if layer.modulation == modulationQAM16 || layer.modulation == modulationQAM64 {
				maxConstellation = layer.modulation
			}
		case modulationQAM16:
			if layer.modulation == modulationQAM64 {
				maxConstellation = layer.modulation
			}
		}
	}
	return maxConstellation
}

func (d *torneDib) adpFineTune(maxConstellation int) uint16 {
	var anaGain uint16
	var adp []uint16
	switch maxConstellation {
	case modulationQAM64:
		anaGain = 0x7
		adp = adpQ64
	case modulationQAM16:
		anaGain = 0x7
		adp = adpQ16
	default:
		anaGain = 0
		adp = adpQDefault
	}
	for i := 0; i < 4; i++ {
		d.dibWriteWord(215+uint16(i), adp[i])
	}
	return anaGain
}

func (d *torneDib) updateAnaGain(anaGain uint16) {
	d.dibWriteWord(116, anaGain)
	if anaGain != 0 {
		for i := 0; i < 10; i++ {
			d.dibWriteWord(80+uint16(i), adcTarget16db[i])
		}
	} else {
		for i := 0; i < 10; i++ {
			d.dibWriteWord(80+uint16(i), adcTarget16db[i]-355)
		}
	}
}

func (d *torneDib) loadAnaFeCoefs(anaFe []int16) {
	if d.isdbtCfgLoaded == 0 {
		for mode := 0; mode < 24; mode++ {
			d.dibWriteWord(117+uint16(mode), uint16(anaFe[mode]))
		}
	}
}

func (d *torneDib) set13segChannel() {
	coffPow := uint16(0x2800)
	d.segMask = 0x1FFF
	if d.isdbtCfgLoaded == 0 {
		d.dibWriteWord(180, 16<<6|9)
		d.dibWriteWord(187, 4<<12|8<<5|0x2)
		coffPow = 0x2800
		for i := 0; i < 6; i++ {
			d.dibWriteWord(181+uint16(i), coffPow)
		}
		d.dibWriteWord(338, 1<<12|1<<10|0<<9|3<<5|1)
		d.dibWriteWord(340, 8<<6|6<<0)
		d.dibWriteWord(341, 4<<3|1<<2|1<<1|1<<0)
		d.dibWriteWord(228, 0)
		d.dibWriteWord(265, 31)
		d.dibWriteWord(205, 0x200F)
	}
	if dib8090PllConfig12MHz.ifreq == 0 {
		d.dibWriteWord(266, ^d.segMask|d.segDiffMask|0x40)
	}
	d.loadAnaFeCoefs(anaFeCoeff13Seg)
}

func (d *torneDib) setSubchannelPrbs(initPrbs uint16) {
	reg1 := d.dibReadWord(1)
	d.dibWriteWord(1, initPrbs<<2|(reg1&0x3))
}

func (d *torneDib) smallFineTune() {
	d.dibWriteWord(352, d.segDiffMask)
	d.dibWriteWord(353, d.segMask)
	d.dibWriteWord(351, uint16(d.c.isdbtSbMode)<<9|uint16(d.c.isdbtSbMode)<<8|13<<4|5)
}

func bw16(v bool) uint16 {
	if v {
		return 1
	}
	return 0
}

func (d *torneDib) setIsdbtCommonChannel(seq uint8, autosearching bool) {
	var pCfrLeftEdge, pCfrRightEdge uint16
	var tmccPow, nbsegDiff uint16
	maxConstellation := modulationDQPSK
	c := &d.c

	if autosearching {
		c.isdbtPartial = 1
	}
	d.dibWriteWord(10, uint16(seq)<<4)
	d.mode = d.fftToMode()
	tmp := d.dibReadWord(1)
	d.dibWriteWord(1, (tmp&0xFFFC)|uint16(c.guardInterval&0x3))
	d.dibModifyWord(274, 0xFFCF, uint16(c.isdbtPartial&1)<<5|uint16(c.isdbtSbMode&1)<<4)

	if c.isdbtPartial != 0 {
		d.segDiffMask = bw16(c.layer[0].modulation == modulationDQPSK) << permuSeg[0]
		for i := 1; i < 3; i++ {
			nbsegDiff += bw16(c.layer[i].modulation == modulationDQPSK) * uint16(c.layer[i].segmentCount)
		}
		for i := uint16(0); i < nbsegDiff && int(i)+1 < 13; i++ {
			d.segDiffMask |= 1 << permuSeg[i+1]
		}
	} else {
		// 原典 (Linux) は前回の呼び出しで残ったマスクへ積算する
		for i := 0; i < 3; i++ {
			nbsegDiff += bw16(c.layer[i].modulation == modulationDQPSK) * uint16(c.layer[i].segmentCount)
		}
		for i := uint16(0); i < nbsegDiff && int(i) < 13; i++ {
			d.segDiffMask |= 1 << permuSeg[i]
		}
	}

	if d.segDiffMask != 0 {
		d.dibModifyWord(268, 0xF9FF, 0x0200)
	} else {
		d.dibWriteWord(268, 2<<9|39)
	}

	for i := 0; i < 3; i++ {
		maxConstellation = d.setLayer(uint8(i), maxConstellation)
	}
	if !autosearching {
		d.layerBNbSeg = c.layer[1].segmentCount
		d.layerCNbSeg = c.layer[2].segmentCount
	}

	d.dibWriteWord(0, d.mode<<13|d.segDiffMask)
	if d.segDiffMask != 0 {
		d.differentialConstellation = 1
	} else {
		d.differentialConstellation = 0
	}

	anaGain := d.adpFineTune(maxConstellation)
	d.updateAnaGain(anaGain)

	if c.isdbtPartial != 0 {
		d.loadAnaFeCoefs(anaFeCoeff3Seg)
	} else {
		d.loadAnaFeCoefs(anaFeCoeff1Seg)
	}

	d.set13segChannel()
	initPrbs := uint16(0xFFF)
	d.smallFineTune()
	d.setSubchannelPrbs(initPrbs)

	for i := uint16(0); i < 13; i++ {
		if (^d.segDiffMask>>i)&1 != 0 {
			enabled := d.segMask &^ d.segDiffMask
			if i == 0 || (enabled>>(i-1))&1 == 0 {
				pCfrLeftEdge += 1 << i
			}
			if i == 12 || (enabled>>(i+1))&1 == 0 {
				pCfrRightEdge += 1 << i
			}
		}
	}
	d.dibWriteWord(222, pCfrLeftEdge)
	d.dibWriteWord(223, pCfrRightEdge)
	d.dibWriteWord(189, ^d.segMask|d.segDiffMask)
	d.dibWriteWord(192, ^d.segMask|d.segDiffMask)
	d.dibWriteWord(225, ^d.segMask|d.segDiffMask)

	if !autosearching {
		d.dibWriteWord(288, (^d.segMask|d.segDiffMask)&0x1FFF)
	} else {
		d.dibWriteWord(288, 0x1FFF)
	}

	d.dibWriteWord(211, d.segMask&^d.segDiffMask)
	d.dibWriteWord(287, ^d.segMask|0x1000)
	d.dibWriteWord(178, 32)

	for i := 0; i < 3; i++ {
		tmccPow += (bw16(c.layer[i].modulation == modulationDQPSK)*4 + 1) * uint16(c.layer[i].segmentCount)
	}
	tmccPow *= 1 << (9 - 2)
	d.dibWriteWord(290, tmccPow)
	d.dibWriteWord(291, tmccPow)
	d.dibWriteWord(292, tmccPow)

	if d.isdbtCfgLoaded == 0 {
		d.dibWriteWord(250, 3285)
	}
	d.isdbtCfgLoaded = 0
}

// waitLock は P_search_end0..2 を内部クロック単位で書き、
// 最後に書いた値を返す。
func (d *torneDib) waitLock(internal, wait0ms, wait1ms, wait2ms uint32) uint32 {
	var value uint32
	for reg := uint16(11); reg < 16; reg += 2 {
		switch reg {
		case 11:
			value = internal * wait0ms
		case 13:
			value = internal * wait1ms
		case 15:
			value = internal * wait2ms
		}
		d.dibWriteWord(reg, uint16((value>>16)&0xFFFF))
		d.dibWriteWord(reg+1, uint16(value&0xFFFF))
	}
	return value
}

func (d *torneDib) autosearchStart() {
	c := &d.c
	var slist uint8
	internal := dib8090PllConfig12MHz.internal

	if d.revision >= 0x8002 && d.autosearchState == autosearchSearchingFFT {
		d.dibWriteWord(37, 0x0065)
		d.dibWriteWord(116, 0x0000)
		d.dibModifyWord(0, 0x1FFF, 0<<13|1<<15)
		d.dibModifyWord(1, 0xFFFC, 0)
		d.dibWriteWord(6, 0)
		d.dibWriteWord(7, 0)
		d.dibWriteWord(8, 0)
		d.dibModifyWord(10, 0x200, 16<<4|0<<0)
		value := d.waitLock(internal, 20, 20, 20)
		d.dibWriteWord(17, 0)
		d.dibWriteWord(18, 200)
		d.dibWriteWord(19, 0)
		d.dibWriteWord(20, 400)
		d.dibWriteWord(21, uint16((value>>16)&0xFFFF))
		d.dibWriteWord(22, uint16(value&0xFFFF))
		d.dibModifyWord(32, 0xF0FF, 9<<8)
		d.dibWriteWord(355, 2)
		d.dibWriteWord(356, 0)
		d.dibWriteWord(357, 0x111)
		d.dibModifyWord(770, 0xDFFF, 1<<13)
		d.dibModifyWord(770, 0xDFFF, 0<<13)
		d.dibModifyWord(0, 0x7FF, 0<<15|1<<13)
	} else if d.revision >= 0x8002 && d.autosearchState == autosearchSearchingGuard {
		c.transmissionMode = transmission8K
		c.guardInterval = guard1_8
		c.inversion = 0
		c.layer[0].modulation = modulationQAM64
		c.layer[0].fec = fec2_3
		c.layer[0].interleaving = 0
		c.layer[0].segmentCount = 13
		slist = 16
		c.transmissionMode = d.foundNfft
		d.setIsdbtCommonChannel(slist, true)
		d.dibWriteWord(6, 0x4)
		d.dibWriteWord(7, 0x8)
		d.dibWriteWord(8, 0x1000)
		d.waitLock(internal, 50, 200, 1000)
		d.dibWriteWord(355, 3)
		d.dibWriteWord(356, 0)
		d.dibWriteWord(357, 0xF)
		value := d.dibReadWord(0)
		d.dibWriteWord(0, 1<<15|value)
		d.dibReadWord(1284)
		d.dibWriteWord(0, value)
	} else {
		c.inversion = 0
		c.layer[0].modulation = modulationQAM64
		c.layer[0].fec = fec2_3
		c.layer[0].interleaving = 0
		c.layer[0].segmentCount = 13
		if c.guardInterval == guardAuto {
			if c.transmissionMode == transmissionAuto {
				c.transmissionMode = transmission8K
				c.guardInterval = guard1_8
				slist = 7
				d.dibModifyWord(0, 0x9FFF, 1<<13)
			} else {
				c.guardInterval = guard1_8
				slist = 3
			}
		} else {
			if c.transmissionMode == transmissionAuto {
				c.transmissionMode = transmission8K
				slist = 2
				d.dibModifyWord(0, 0x9FFF, 1<<13)
			} else {
				slist = 0
			}
		}
		d.setIsdbtCommonChannel(slist, true)
		d.dibWriteWord(6, 0x4)
		d.dibWriteWord(7, 0x8)
		d.dibWriteWord(8, 0x1000)
		d.waitLock(internal, 50, 100, 1000)
		value := d.dibReadWord(0)
		d.dibWriteWord(0, 1<<15|value)
		d.dibReadWord(1284)
		d.dibWriteWord(0, value)
	}
}

// autosearchIrq: 0 保留、1 失敗、2 成功、3 FFT 相関の通過。
func (d *torneDib) autosearchIrq() int {
	irqPending := d.dibReadWord(1284)
	if d.revision >= 0x8002 && d.autosearchState == autosearchSearchingFFT {
		if irqPending&0x1 != 0 {
			return 3
		}
	} else {
		if irqPending&0x1 != 0 {
			return 1
		}
		if irqPending&0x2 != 0 {
			return 2
		}
	}
	return 0
}

func (d *torneDib) viterbiState(on bool) {
	tmp := d.dibReadWord(771)
	if on {
		d.dibWriteWord(771, tmp&0xFFFD)
	} else {
		d.dibWriteWord(771, tmp|1<<1)
	}
}

func (d *torneDib) setDds(offsetKhz int32) {
	absOffsetKhz := uint32(offsetKhz)
	if offsetKhz < 0 {
		absOffsetKhz = uint32(-offsetKhz)
	}
	dds := dib8090PllConfig12MHz.ifreq & 0x1FFFFFF
	var invert uint16
	if dib8090PllConfig12MHz.ifreq&(1<<25) != 0 {
		invert = 1
	}
	ratio := uint32(2)
	unitKhzDdsVal := int32(67108864 / dib8090PllConfig12MHz.internal)
	if offsetKhz < 0 {
		unitKhzDdsVal *= -1
	}
	if invert != 0 {
		dds -= absOffsetKhz * uint32(unitKhzDdsVal)
	} else {
		dds += absOffsetKhz * uint32(unitKhzDdsVal)
	}
	if absOffsetKhz <= dib8090PllConfig12MHz.internal/ratio {
		d.dibWriteWord(26, invert)
		d.dibWriteWord(27, uint16(dds>>16)&0x1FF)
		d.dibWriteWord(28, uint16(dds&0xFFFF))
	}
}

func (d *torneDib) setFrequencyOffset() {
	currentRf := 1000 * d.tCurrentRf
	currentRf /= 1000
	totalDdsOffsetKhz := int32(currentRf) - int32(d.c.frequency)/1000
	d.setDds(totalDdsOffsetKhz)
}

var isdbtSymbolDuration = []uint16{26, 101, 63, 0}

// getSymbolDuration: 100 µs 単位。6 MHz では割り算が 0 になり
// どのモードでも 1。
func (d *torneDib) getSymbolDuration() uint32 {
	var i int
	switch d.c.transmissionMode {
	case transmission2K:
		i = 0
	case transmission4K:
		i = 2
	default:
		i = 1
	}
	return uint32(isdbtSymbolDuration[i])/(d.c.bandwidthHz/1000) + 1
}

func (d *torneDib) setIsdbtLoopParams(loopStep int) {
	var reg32, reg37 uint16
	switch loopStep {
	case loopTune1:
		reg32 = uint16((9-d.mode)<<12 | 6<<8 | 0x80)
		reg37 = uint16(3<<5 | 0<<4 | (8 - d.mode))
	case loopTune2:
		reg32 = uint16((11-d.mode)<<12 | 6<<8 | 0x80)
		reg37 = uint16((5+d.mode)<<5 | (10 - d.mode))
	}
	d.dibWriteWord(32, reg32)
	d.dibWriteWord(37, reg37)
}

func (d *torneDib) demodRestart() {
	d.dibWriteWord(770, 0x4000)
	d.dibWriteWord(770, 0x0000)
}

func (d *torneDib) setSyncWait() {
	var syncWait uint16
	switch d.c.transmissionMode {
	case transmission8K:
		syncWait = 256
	case transmission4K:
		syncWait = 128
	default:
		syncWait = 64
	}
	if cfgDiversityDelay == 0 {
		syncWait = uint16((int(syncWait)*(1<<uint(d.c.guardInterval))*3)/2 + 48)
	} else {
		syncWait = uint16((int(syncWait)*(1<<uint(d.c.guardInterval))*3)/2 + cfgDiversityDelay)
	}
	d.dibModifyWord(273, 0x000F, syncWait<<4)
}

// getTimeout: delay は 100 µs 単位 (symbolDependent のときは
// シンボル数)。期限はミリ秒へ切り上げる。
func (d *torneDib) getTimeout(delay uint32, symbolDependent bool) uint64 {
	if symbolDependent {
		delay *= uint32(d.symbolDuration)
	}
	return d.nowMs() + (uint64(delay)*100+999)/1000
}

func (d *torneDib) readLock() uint16 {
	return d.dibReadWord(568)
}

func isManualMode(c *dibChannel) bool {
	nSegs := 0
	if c.deliverySystem != systemISDBT {
		return false
	}
	if c.transmissionMode == transmissionAuto {
		return false
	}
	if c.guardInterval == guardAuto {
		return false
	}
	if c.isdbtLayerEnabled == 0 {
		return false
	}
	for i := 0; i < 3; i++ {
		if c.isdbtLayerEnabled&(1<<uint(i)) == 0 {
			continue
		}
		if c.layer[i].segmentCount > 13 || c.layer[i].segmentCount == 0 {
			c.isdbtLayerEnabled &^= 1 << uint(i)
			continue
		}
		nSegs += int(c.layer[i].segmentCount)
		if c.layer[i].modulation == modulationQAMAuto || c.layer[i].fec == fecAuto {
			return false
		}
	}
	if nSegs == 0 || nSegs > 13 {
		return false
	}
	return true
}

// dibTune は復調器の状態機械を 1 段階進め、次の段階までの
// 待ち (100 µs 単位) を返す。機械が止まれば 0。
func (d *torneDib) dibTune() int {
	c := &d.c
	var locks uint16
	var deeperInterleaver uint16
	ret := 1
	now := d.nowMs()

	switch d.tuneState {
	case demodStart:
		d.readUncBlocks()
		d.status = statusTunePending
		if isManualMode(c) {
			d.channelParametersSet = 1
		} else {
			d.channelParametersSet = 0
		}
		d.viterbiState(false)
		d.dibModifyWord(285, 0x60, 0)
		d.setFrequencyOffset()
		d.setBandwidth(c.bandwidthHz / 1000)
		if d.channelParametersSet == 0 {
			d.autosearchState = autosearchSearchingFFT
			d.foundNfft = transmissionAuto
			d.foundGuard = guardAuto
			d.tuneState = demodSearchNext
		} else {
			d.autosearchState = autosearchDone
			d.tuneState = demodStep3
		}
		d.symbolDuration = uint8(d.getSymbolDuration())

	case demodSearchNext:
		d.autosearchStart()
		ret = 15
		d.tuneState = demodStep1

	case demodStep1:
		switch d.autosearchIrq() {
		case 1:
			d.status = statusTuneFailed
			d.autosearchState = autosearchDone
			d.tuneState = demodStop
		case 2:
			d.status = statusFFTSuccess
			d.tuneState = demodStep3
			if d.autosearchState == autosearchSearchingGuard {
				d.tuneState = demodStep2
			} else {
				d.autosearchState = autosearchDone
			}
		case 3:
			d.tuneState = demodStep2
		}

	case demodStep2:
		switch d.autosearchState {
		case autosearchSearchingFFT:
			var corm [4]uint32
			maxValue := 0
			corm[2] = uint32(d.dibReadWord(594))<<16 | uint32(d.dibReadWord(595))
			corm[1] = uint32(d.dibReadWord(596))<<16 | uint32(d.dibReadWord(597))
			corm[0] = uint32(d.dibReadWord(598))<<16 | uint32(d.dibReadWord(599))
			for findIndex := 1; findIndex < 3; findIndex++ {
				if corm[maxValue] < corm[findIndex] {
					maxValue = findIndex
				}
			}
			switch maxValue {
			case 0:
				d.foundNfft = transmission2K
			case 1:
				d.foundNfft = transmission4K
			default:
				d.foundNfft = transmission8K
			}
			d.tuneState = demodSearchNext
			d.autosearchState = autosearchSearchingGuard
			ret = 10
		case autosearchSearchingGuard:
			d.foundGuard = int(d.dibReadWord(570) & 0x3)
			d.tuneState = demodStep3
		default:
			d.status = statusTuneFailed
			d.autosearchState = autosearchDone
			d.tuneState = demodStop
		}

	case demodStep3:
		d.setIsdbtLoopParams(loopTune1)
		d.setIsdbtCommonChannel(0, false)
		d.tuneState = demodStep4

	case demodStep4:
		d.demodRestart()
		d.setSyncWait()
		d.setDiversityIn(d.diversityOnoff)
		locks = (d.dibReadWord(180) >> 6) & 0x3F
		d.timeoutMs = d.getTimeout(2*uint32(locks), true)
		d.tuneState = demodStep5

	case demodStep5:
		locks = d.readLock()
		if locks&(0x3<<11) != 0 {
			d.updateTimf()
			if d.differentialConstellation == 0 {
				d.timeoutMs = d.getTimeout(20*uint32((d.dibReadWord(188)>>5)&0x1F), true)
				d.tuneState = demodStep7
			} else {
				d.tuneState = demodStep8
			}
		} else if now > d.timeoutMs {
			d.tuneState = demodStep6
		}

	case demodStep6:
		d.viterbiState(true)
		d.setIsdbtLoopParams(loopTune2)
		d.tuneState = demodStop
		d.status = statusTuneFailed

	case demodStep7:
		locks = d.readLock()
		if locks&(1<<10) != 0 {
			ret = 14
			d.tuneState = demodStep8
		} else if now > d.timeoutMs {
			d.tuneState = demodStep6
		}

	case demodStep8:
		d.viterbiState(true)
		d.setIsdbtLoopParams(loopTune2)
		d.tuneState = demodStep9
		d.status = statusLocked

	case demodStep9:
		if (d.dibReadWord(1291)>>9)&0x1 != 0 {
			for i := 0; i < 3; i++ {
				if uint16(c.layer[i].interleaving) >= deeperInterleaver {
					if c.layer[i].segmentCount > 0 {
						deeperInterleaver = uint16(c.layer[0].interleaving)
						d.longestIntlLayer = uint8(i)
					}
				}
			}
			switch deeperInterleaver {
			case 0:
				locks = 2
			case 3:
				locks = 8
			default:
				locks = 2 * deeperInterleaver
			}
			if d.diversityOnoff != 0 {
				locks *= 2
			}
			d.timeoutMs = now + 200*uint64(locks)
			d.tuneState = demodStep10
		} else {
			d.tuneState = demodStop
		}

	case demodStep10:
		locks = d.readLock()
		if locks&(1<<(7-d.longestIntlLayer)) != 0 {
			d.status = statusDataLocked
			d.tuneState = demodStop
		} else if now > d.timeoutMs {
			if locks&(0x7<<5) != 0 {
				d.status = statusDataLocked
			} else {
				d.status = statusTuneFailed
			}
			d.tuneState = demodStop
		}
	}

	if d.tuneState == demodStop {
		ret = 0
	}
	if ret > 0 && d.tuneState > demodStep3 {
		return ret * int(d.symbolDuration)
	}
	if ret > 0 && ret < int(d.symbolDuration) {
		return int(d.symbolDuration)
	}
	return ret
}

func (d *torneDib) readStatusBits() int {
	lock := d.readLock()
	stat := 0
	if (lock>>13)&1 != 0 {
		stat |= feHasSignal
	}
	if (lock>>8)&1 != 0 {
		stat |= feHasCarrier
	}
	if (lock>>1)&0xF == 0xF {
		stat |= feHasSync
	}
	if (lock>>12)&1 != 0 && (lock>>5)&7 != 0 {
		stat |= feHasLock
	}
	if (lock>>12)&1 != 0 {
		if d.dibReadWord(554)&0x01 != 0 {
			stat |= feHasViterbi
		}
		if d.dibReadWord(555)&0x01 != 0 {
			stat |= feHasViterbi
		}
		if d.dibReadWord(556)&0x01 != 0 {
			stat |= feHasViterbi
		}
	}
	return stat
}

// getFrontend は自動探索が見つけたパラメーターをチャンネルへ
// 読み戻す。
func (d *torneDib) getFrontend() {
	c := &d.c
	c.bandwidthHz = 6000000
	if d.readStatusBits()&feHasSync == 0 {
		return
	}
	d.dibReadWord(508)
	val := d.dibReadWord(570)
	c.inversion = int((val & 0x40) >> 6)
	switch (val & 0x30) >> 4 {
	case 1:
		c.transmissionMode = transmission2K
	case 2:
		c.transmissionMode = transmission4K
	default:
		c.transmissionMode = transmission8K
	}
	switch val & 0x3 {
	case 0:
		c.guardInterval = guard1_32
	case 1:
		c.guardInterval = guard1_16
	case 2:
		c.guardInterval = guard1_8
	case 3:
		c.guardInterval = guard1_4
	}
	val = d.dibReadWord(505)
	c.isdbtPartial = uint8(val & 1)
	for i := 0; i < 3; i++ {
		val = d.dibReadWord(493+uint16(i)) & 0x0F
		c.layer[i].segmentCount = uint8(val)
		val = d.dibReadWord(499+uint16(i)) & 0x3
		if val == 3 {
			val = 4
		}
		c.layer[i].interleaving = uint8(val)
		val = d.dibReadWord(481 + uint16(i))
		switch val & 0x7 {
		case 1:
			c.layer[i].fec = fec1_2
		case 2:
			c.layer[i].fec = fec2_3
		case 3:
			c.layer[i].fec = fec3_4
		case 5:
			c.layer[i].fec = fec5_6
		default:
			c.layer[i].fec = fec7_8
		}
		val = d.dibReadWord(487 + uint16(i))
		switch val & 0x3 {
		case 0:
			c.layer[i].modulation = modulationDQPSK
		case 1:
			c.layer[i].modulation = modulationQPSK
		case 2:
			c.layer[i].modulation = modulationQAM16
		default:
			c.layer[i].modulation = modulationQAM64
		}
	}
}
