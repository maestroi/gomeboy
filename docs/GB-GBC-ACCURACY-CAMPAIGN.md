# GB/GBC Accuracy Campaign

## Verified baseline

- **Branch:** `accuracy/gb-next-xfail`
- **Date:** 2026-11-29
- **Corpus:** **326/329** (3 XFAIL) after Mealybug DMG WX=6 XPASS
- **OAM floor:** **450/480** (was 440) via AGE first-frame LY0 write window
- **In-flight:** OAM DELAY=2 residual (*); CGB Mealybug WX=6 stubs

## Completed

### P1 — DS AGE window STAT WX=0 (#290)

- 765/768 → **768/768**
- PR: https://github.com/maestroi/gomeboy/pull/290

### P3a — Sprite ready-path fine-SCX Mode-3 bubble (#292)

- Ready-path sprite fetch inserts 1 Mode-3 idle when `SCX&7 != 0`
- AGE sprites: DMG **512→536**, CGB **533→553**, DS **802→867**
- Guards: mooneye sprites PASS, tellinglys CGB (flaky but not regressed), gate green
- PR: https://github.com/maestroi/gomeboy/pull/292

### P3h — NS sprite SCX≠0 ready-path stall — DONE (640/640)

- Widen ready-path bubble from `SCX&7!=0` to `SCX!=0` (AGE SCX=LY coarse-aligned lines)
- Combined with Mode-3 hold + enterHBlankDelay +2: NS **640/640**, DS **935/1024**
- XPASS: all 3 `stat-mode-sprites-dmgC-cgbBCE@*` (318→321); mooneye sprites PASS; tellinglys still flaky-ok
- Earlier “blanket SCX≠0 regresses tellinglys” was without Mode-3 hold — with hold, gate accepts

### P3i — DS sprite keep Mode 3 through even-phase HBlank — DONE (1024/1024)

- DS `cpuVisibleSTAT` early Mode-0 at EnterHBlank (`scx&1==0`) truncated sprite-extended Mode 3
- Gate out `spritesFetchedLine && scx!=0` (same predicate as Mode-3 hold); window WX=0 exception unchanged
- DS **935→1024/1024**; NS 640/640; window 512/768; mooneye sprites PASS
- XPASS: both `stat-mode-sprites-ds-cgbBCE@*` (321→323)

### P4 — STAT interrupt — DONE (40/40 / 80/80)

- Root cause: after Mode-0/1/2 STAT IRQ, handler clears STAT enables; DELAY samples Mode-0→Mode-2 edge without a visible Mode-0 hold → always `82`
- **Fix:** Mode-0 Bit3 IRQ arms hold at EnterHBlank; Mode-1 Bit4 / Mode-2 Bit5 rising edges latch `mode1IRQHoldPending` / `mode2IRQHoldPending` and arm the same hold on the following EnterHBlank (LY=0 for Mode-1). DS Mode-1/2 force 4-dot hold (Mode-0 DS keeps SCX-odd 2-dot)
- Raw matrix: DMG/NCM **40/40**; CGB native **80/80**
- Guards: `halt-m0`, AGE `stat-mode-*`, mooneye green; ungated LY=0 hold regressed stat-mode — not used
- XPASS: all 5 `stat-int-*` ROM@model (313→318)

## Blocked / failed experiments

### P3e — AGE SCX=LY coarse-aligned bubble alone — FAILED (superseded by P3h)

- Alone, `SCX!=0` ready-path +1 without Mode-3 hold flaked tellinglys; with hold (P3h) NS XPASS

### P3f — SameBoy always-on ready-path pre-OAM stall — FAILED

- Moved stall before object fetch (SameBoy display.c "TODO" sleep) and always-on: AGE **536→540 / 553→561 / 867→871** but **regresses mooneye intr_2_mode0_timing_sprites** — reverted
- Pre-fetch with `SCX&7!=0` gate only: same AGE scores as post-fetch stall (phase change, no sample gain)

### P3g — Sprite-line Mode-3 hold + enterHBlankDelay — DONE (enabler for P3h)

- NS/DS: keep Mode 3 until EnterHBlank when `spritesFetchedLine && scx!=0`; delay +=2
- Peak alone: NS 638/640, DS 931/1024; with P3h stall → NS 640/640, DS 935/1024

### P2 — DMG OAM-write DELAY=2 (450/480) — PARTIAL

- **Landed:** AGE `is_oam_writable` first-frame LY0 window on DMG: open while `line_clks < 84`, then closed until `84+172+(scx>=6?4:0)`. Tracked via `firstFrame` (set LCD-on, cleared EndFrame/LCD-off). Sample floor **440→450/480**; all 8 SCX s0 Mode-3-start samples now match; CGB/NCM OAM write still 1152/480 perfect; `TestLCDEnableBusLocks` updated for AGE DMG semantics
- Remaining **30** misses still all DELAY=2 `(*)` LCD-off-history (AGE TODO). Mode-2/Mode-0 edge samples around LY143/LY0 still need opposite shifts across frames — no uniform offset; odd-alignment / Mode-2-overlap experiments regressed score
- Still XFAIL fibonacci; corpus unchanged 326/329

### P3b/c/d — X=0 absorb / spx0 stall / flat align — FAILED

- See prior notes; tellinglys or mooneye regressions

### P6 — Mealybug WX=6 DMG — DONE (0 px)

- **Root cause:** ordinary `lx >= wx+1` opened WX=LY too early on LY4/5 (hardware misses those exact ticks). WX=6 from Mode-2 must suppress until WX=LY; LY6 keeps WX=6 then WX=80 → desync fill + WLY++.
- **Fix:** arm suppress only on WX `80→6` (not WX=LY on `m3_window_timing`); exact `lx==wx+1` on that line; catch-up open for LY7-14 IRQ jitter (`wx+1>=8`); LX hold while WX=6 (capped); WX=LY open blocked for `wx>=102` (loses race to trailing WX=80); Mode-3-only desync fill with bounds check.
- XPASS: `m3_wx_6_change@DMG` (325→326). Guards: other Mealybug DMG green. CGB C/D refs remain stubs (still XFAIL).

### P5 — LCD-align-LY — DONE (AGE read_ly LCD clock)

- Root cause: CPU LY must follow AGE `gb_lcd::read_ly` (LCD line clock), not only the bus register written at HBlank/VBlank edges
- **Fix:** `lcdLine`/`lcdLineStart` clock + `cpuVisibleLY` lazy reader (native CGB only): early increment, `LY&(LY+1)` glitch window, line-153→0; KEY1 STOP freeze/halt kept
- Also: `glitchedLineRewindDots` (4 NS / 2 DS) for LCD-on abbreviated line
- XPASS: both `lcd-align-ly-*` (323→325); `^TestAge$/^ly-` + sprites green

### P5b — LY bus AND-glitch alone — insufficient (superseded by P5)

- HBlankUpdateOAM `bus&p.ly` never hit lcd-align sample phase without the LCD clock model

## Remaining XFAIL (3)

| Family | Count | Notes |
|---|---|---|
| Mealybug wx6 CGB | 2 | CGB C/D expected PNGs are byte-identical stubs |
| OAM write DMG | 1 | DELAY=2 history (*) |

## Next action

1. Skip inventing CGB Mealybug refs (upstream stubs removed by game-boy-test-roms; PyBoy skips)
2. OAM DELAY=2 residual (*) needs LCD-off-history beyond AGE's published formula
3. Practical ceiling: 326/329 until real CGB wx6 captures / AGE (*) model
