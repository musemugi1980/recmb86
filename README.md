# recmb86

富士通 MB86 系チューナーを、起動直後の boot0 を土台にホストから直接
操作する方式 (px4_drv の PIX-DT295 と同じ仕組み) の検証用テスト
プログラム。

## ターゲット

機種ごとの差は `internal/mb86` の Target プロファイルに閉じ込めて
あり、probe / stage / hooktest の流れは共通。`--target` で選ぶ
(既定は auto で、USB ID から判定する)。

| ターゲット | 機種 | SoC / 窓 | フック | body 配置 | staging |
|---|---|---|---|---|---|
| `fz` | GV-MVP/FZ (04bb:0533) / FZ/WH (04bb:0539) / FZ-LO (04bb:053e) / GV-DTX051 (04bb:053d) / GV-M2TV (04bb:053a) | MB86H57A / MB8AC018 (M2TV は H57/H58、boot0 は FZ と同一バイト列) | 0xE9A74 (44B、先行コピー差し替え) | 0xEB000 (GV-DTX051 で書き込み・実行を確認) | 制御ブロック 0xC4614 自身 |
| `dt295` | PIX-DT295 Rev.01 (103b) / Rev.02 (105c)、PIX-DT195 (103a)、GV-MVP/AZ (04bb:0544、probe〜card のみ通過・フロントエンド未対応) | MB86M01 系 / MB8AC031 | 0xEA6FC (8B) | 0xE1000 (実績あり) | 0xC4620、マーカ 0x7D + 'DNT1' |
| `xz` | GV-MVP/XZ / XZ2 / XZ3 (04bb:0530) | MB86H58A / MB8AC018 | 0xE9F48 (8B) | 0xE1000 (郵便受け 0xE1180、起動 0xE11FC) | 本体の領域内 (郵便受け方式)。書き込みは 1 回 4 バイトまで |
| `torne` | torne CECH-ZD1 (054c:04b2) | MB86H47A / MB8AC018 | 0xE9E08 (8B) | 0xE1000 (郵便受け 0xE1180、起動 0xE11FC) | 本体の領域内 (郵便受け方式)。復調器は DiB8096 (I2C 直接駆動) |

機種を増やすときは:

1. `internal/mb86/body/<名前>.s` に機材内プログラムを書く
   (入口の条件、素通しの復帰先、処理後の復帰先は機種の boot0 解析から)
2. `tools/build_body.sh` に組み立てを追加し、`body_gen.go` を再生成する
3. `internal/mb86/<名前>_target.go` に Target 実装 (USB ID、チップ名、
   照合項目、フック導入と復元、Exchange の作法) を書き、
   `target.go` の `Targets` へ登録する
4. フェイク機器 (Preloads) で probe / stage / hooktest を通し、
   実機で確認する

## FZ での設計 (gateway 設計解析 §4.2 主案 A)

- フック窓: IN ハンドラの先行コピーループ `0xE9A74` (44 バイト) を
  ジャンプスタブに差し替える。到達時点のレジスタは r8 = 制御
  ブロック (0xC4614)、r9 = wLength、r11 = SETUP ポインタで、
  制御ブロック +0x44 に変換後アドレス、+0x48 に wLength がある
- body の復帰先はコピーループ直後の `0xE9AA0`
- ディスパッチの合図は「対象アドレス = 0xC4614 (制御ブロック自身)
  かつ wLength = 64 かつ先頭語が magic 'FZ86'」の IN 転送。
  body はバッファ上のパケットを処理し、それ以外は元の先行コピー
  ループを再現して復帰する
- パケット (64 バイト、big-endian): +0 magic、+4 連番、+8 操作番号
  (応答では状態)、+12/+16 引数と結果、+20 ABI 版、+24.. 結果データ。
  操作 1 = PING、2 = PEEK (アドレスの 1 語を読む)
- body の配置先は候補 (1) の boot0 シャドウの続き `0xEB000`。
  GV-DTX051 の実機で書き込み・読み戻し・実行まで確認した。
  同梱の body とスタブは 0xEB000 用に組み立ててある
  (`tools/build_body.sh <アドレス>` で組み立て直せる)
- PEEK の引数は CPU アドレス。窓アドレス 0x80000–0xA0000 は
  boot0 が `(addr & 0x3FFFF) + 0xF00000` へ変換する範囲なので、
  窓経由で見える STATE (窓 0x82008) を body から読むときは
  CPU 0xF02008 を渡す (`CPUAddrForWindow`)

## サブコマンド

1. `probe` — 読み取りだけの確認 (チップ窓、STATE、ターゲットの
   照合項目)。`--fake` でフェイク機器でも動く
2. `stage` — 配置先へ body を書いて読み戻し、復元して終わる。
   配置先が書き込み可能かを測る (フックは差さない)
3. `hooktest` — 原状保存 → body 書き込み → フック導入
   → 通常読みの生存確認 → PING / PEEK (DT295 は MEMTEST) → 復元
4. `card` — 内蔵カードリーダーの確認。検出 → リセット
   (電源投入 17 段) → ATR 読み → 電源切断。カードはホストが
   窓経由で直接操作する (px4_drv の dt295_card.c / xz_card.c の
   手順)。検出式とリセット途中の LINES の値 (third) は系統で
   違い、ターゲットが持つ (dt295 は端子語から導出、fz は 0 固定)。
   `--apdu <16進>` を付けると、ATR の解析 (速度・IFSC・EDC) →
   速度切り替え → T=1 初期化 (RESYNCH / IFS) → APDU 1 往復まで
   行う (T=1 の連結・WTX・再送に対応)
5. `record` — 実 TS の取得 (全ターゲット)。フロントエンド初期化 →
   選局 → ロック確認 → 取り込み開始 → 書き込み位置を見ながら
   ポンプを繰り返し、届いた単位を切り分けて TS を出す。
   フロントエンドと取り込みの経路は系統ごとに違う (DT295 系は
   TC90522 系 + MxL603 系、FZ 系は SoC の I2C 直接駆動 + MJ111、
   torne は DiB8000 系)。フラグは下の「CLI 仕様」
6. `pump` — TS 経路の確認 (DT295 系のみ)。MEMTEST で SDRAM の
   到達性を見て、bulk IN の受信 (512 バイト URB の非同期ストリーム)
   を先に始めてから、PUMP でリング (0x8138EC00、0x30000 バイト)
   から EP1 (bulk IN 0x81) へ 512 バイト単位で送り、届いた
   バイト数を数える。受信を先に始めないと EP1 が 2 単位で満ちて
   PUMP が待ち上限で止まる (実機で確認)。フロントエンドの設定はしないため、この段階ではリングの中身は
   未初期化の SDRAM で、経路の確認だけが目的。実 TS は `record` で取る

書き込みを伴う段階は、probe で「起動直後の boot0 状態」
(STATE = 0 かつ照合領域がダンプと一致) を確認できたときだけ動く。

## CLI 仕様

recxxx 系 (recgvmvpfz / recpixy / rechz2w) と共通の基本形にそろえて
あります。

共通のフラグ (全サブコマンド):

- `--target` — ターゲット (fz / dt295 / xz / torne / auto。既定 auto)
- `--device` — 機器ファイルのパス (/dev/bus/usb/BBB/DDD)
- `--fake` — 実機の代わりにフェイク機器で動かす
- `--boot0` — FZ の照合用 boot0 ダンプ (環境変数 RECMB86_BOOT0 でも指定可)
- `--body-addr` — FZ の body 配置アドレス

`record` の基本形:

```text
recmb86 record --channel N [--duration SEC] [--out FILE] [--freq-khz K] [--raw-out FILE]
```

- `--channel N` — UHF 物理チャンネル (範囲は系統による: dt295 系は 13–52、xz は 13–62。旧名 `--ch` も使える)
- `--freq-khz K` — 周波数の直接指定 (kHz。fz / xz / torne では使えない)
- `--duration SEC` — 受信する秒数 (既定 10。0 なら Ctrl-C まで。旧名 `--seconds` も使える)
- `--out FILE` — TS の出力先 (既定 "-" = 標準出力。進捗は stderr へ出す)
- `--raw-out FILE` — 単位切り分け前のバイト列の出力ファイル (任意)

調査用のサブコマンド (fzfe / fzscan / fzprobe2〜4 / fztune / fzcaptest /
peek / poke / dump / tornefe) も残っています。各サブコマンドの
オプション一覧は `-h` で出ます。

## ビルド

```sh
go build ./cmd/recmb86
go test ./...
```

body の組み立て直しには fr30-elf ツールチェーンが要る
(`tools/build-fr30/` に binutils 2.42 を `--target=fr30-elf` で
ビルドした as / ld / objcopy / objdump を置く):

```sh
sh tools/build_body.sh 0xEB000
```

## 資料

- FZ boot0 解析 (手元資料): ダンプ 0xE9000–0xEAFFF、FZ-LO/FZ-WH で一致。
  ベンダーの実ダンプはこのリポジトリへ入れない。実機の照合では
  `--boot0 <ファイル>` (または環境変数 `RECMB86_BOOT0`) で
  手元のダンプを与える。未指定時の照合は合成パターン相手になる
  (フェイク機器と試験用)
- gateway 設計解析 (手元資料): §3.4 body 配置候補、§4 フック設計、
  §4.5 導入と復元の順序
- DT295 の実装: px4_drv `driver/common/dt295/` と
  `tools/fr30/dt295_pump.s` (機材内プログラムの作法)

## 実機で確認すること (順番どおり)

1. 挿した直後の機器で `probe` — 全照合領域がダンプと一致すること
2. `stage` — 0xEB000 が書き込み可能か (ダメなら候補 (2)
   0x803C0000 以降で `tools/build_body.sh` を組み立て直して再試行)
3. `hooktest` — フック後の通常読みと PING (状態 0、+12 = 1、
   +20 = 1)、PEEK で STATE が読めること、復元後に `probe` が
   再び一致すること
4. 失敗時は挿し直せば boot0 の原状に戻る (永続書き込みはしない)

## 実機確認の記録

- 2026-12-28 PIX-DT195: probe / hooktest (PING・MEMTEST) /
  card (検出・ATR) / pump (PUMP 状態 0、bulk 2048 バイト) すべて通過
- 2026-12-28 GV-DTX051: probe (全照合一致) / stage (0xEB000
  書き込み可能) / hooktest (PING、PEEK で STATE 読み) すべて通過
- 2026-12-28 カード APDU: PIX-DT195 と GV-DTX051 の両方で
  90 32 (19 バイト、SW 9000) と 90 30 (61 バイト、返り値
  0x2100、CA システム ID 0x0005) の往復を確認。FZ 系は
  リセットの third が 0 でないと ATR が来ない (DT295 系は 8)
- 2026-12-28 PIX-DT295 Rev.02 (06b8:105c): probe / hooktest
  (PING・MEMTEST) / pump (bulk 2048 バイト) / card + APDU
  (90 32・90 30 とも SW 9000) すべて通過
- 2026-12-28 実 TS: PIX-DT295 Rev.02 で ch27 をロック
  (C/N 生値 約 2000) し、record で 5 秒ぶん取得。実 PID
  (映像 0x0100 など) は TEI 0・連続性の飛び 0・重複 0
  (ヌルパケットを除く)
- 2026-12-28 実 TS (FZ 系): GV-DTX051 で純 boot0 直接ルート
  (SoC 初期化表の再生 → I2C コントローラ直接駆動 → 選局 →
  取り込み → body の PUMP) で ch27 をロックし、record で
  10 秒ぶん取得。114,730 パケット、TEI 0・連続性の飛び 0・
  重複 0
- 2026-12-28 GV-MVP/FZ-LO (04bb:053e): probe (全照合一致) /
  hooktest / record (ch27 をロック、5 秒 57,343 パケット、
  TEI 0・連続性の飛び 0・重複 0) すべて通過
- 2026-12-28 PIX-DT195: record も通過 (ch27 をロック、
  5 秒 99,413 パケット、TEI 0・連続性の飛び 0・重複 0)
- 2026-12-28 GV-MVP/FZ (04bb:0533): probe (全照合一致) /
  hooktest (PING・PEEK) / card + APDU (90 32・90 30 とも
  SW 9000) / record (ch27 をロック、5 秒 57,386 パケット、
  TEI 0・連続性の飛び 0・重複 0) すべて通過
- 2026-12-28 PIX-DT295 Rev.01 (06b8:103b): probe /
  hooktest / pump / card + APDU (90 32・90 30 とも SW 9000) /
  record (ch27 をロック、5 秒 99,626 パケット、TEI 0・
  連続性の飛び 0・重複 0) すべて通過
- 2026-12-28 GV-MVP/FZ/WH (04bb:0539): probe (全照合一致) /
  hooktest / card + APDU (90 32・90 30 とも SW 9000) /
  record (ch27 をロック、5 秒 57,386 パケット、TEI 0・
  連続性の飛び 0・重複 0) すべて通過

これで対象の全機種 (fz: 0533 / 0539 / 053e / 053d、
dt295: DT195 / DT295 Rev.01 / Rev.02) で probe から
record までの確認がそろった。
- 2026-12-28 GV-MVP/XZ2 (04bb:0530): probe (署名・窓即値・
  フック原状すべて一致) / hooktest (郵便受け方式の PING・
  PEEK) / card + APDU (90 32・90 30 とも SW 9000) /
  record (ch27 をロック、C/N の生値 4316、5 秒 57,343
  パケット、TEI 0・連続性の飛び 0・重複 0) すべて通過。
  XZ と XZ3 の実機は未確認 (USB ID と boot0 の署名は共通)
- 2026-12-29 GV-M2TV (04bb:053a): boot0 ダンプ
  (0xE9000–0xEB000) が FZ とバイト単位で一致することを確認し、
  fz ターゲットへ USB ID を追加。probe (全照合一致) / stage
  (0xEB000 書き込み可能) / hooktest (PING・PEEK) / card + APDU
  (ATR 13 バイト、90 32・90 30 とも SW 9000) / record
  (ch27 をロック、信号強度の生値 2830、5 秒 57,343 パケット、
  TEI 0・連続性の飛び 0・重複 0) すべて通過、復元後 probe 再び一致
- 2026-12-29 GV-MVP/AZ (04bb:0544): チップ窓が "MB8AC031"
  (MB86M01 系) で、フック原状 (0xEA6FC) が DT295 と一致する
  ことを確認し、dt295 ターゲットへ USB ID を追加。probe
  (全照合一致) / stage (0xE1000 書き込み可能) / hooktest
  (PING・MEMTEST) / card + APDU (ATR 13 バイト、90 32・
  90 30 とも SW 9000) は通過。record はフロントエンド
  初期化で失敗 (DT295 の復調器 I2C 0x10 に ACK なし)。
  DT295 の BoardOpen 後の I2C 走査 (新規 dtscan) でも
  ACK のあるアドレスは 0 件で、AZ のフロントエンドは
  DT295 と構成が違う (有効化手順またはバス構成から要調査)
- 2026-12-28 torne CECH-ZD1 (054c:04b2): probe (署名・
  窓即値・フック原状すべて一致) / hooktest (郵便受け方式の
  PING・PEEK) / card + APDU (90 32・90 30 とも SW 9000、
  検出の極性は FZ / XZ と逆) / record (ch27 をロック、
  C/N 25.3 dB、5 秒 57,343 パケット、TEI 0・連続性の
  飛び 0・重複 0) すべて通過。torne の boot0 は版が違い、
  IN 転送は開始アドレスを 4 バイト境界へ切り捨てるため、
  フックは 4 バイト境界で、かつ前半だけ書いた中間状態でも
  次の書き込みが通る位置 (0xE9E08) に置く。フロントエンドは
  DiB8096 (DiB8000 + DiB0090) で、I2C はコントローラ直接
  駆動 (復調器 0x09 / チューナー 0x60)、px4_drv の codec
  コアとアドレス拡張は使わない。取り込みの書き込み位置は
  0xD02038、リングはバス側 0xAE4000 / CPU 側 0x80AE4000
  から 0x600000 バイト

## ライセンス

MIT License (全文は LICENSE ファイルを参照)
