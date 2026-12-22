# Phase 3: Custom `LOADING.KWI` Boot & Hardware Platform Survey

This document records the first verified boot of a modified `LOADING.KWI` firmware image on a 4.7 GB single-layer DVD-R in the 2006 Subaru Legacy 3.0R factory navigation unit (`© 2004 KENWOOD CORPORATION`, rev. `0910`), alongside static MIPSEL findings on `ATAPI`, software reload paths, display/VRAM/CLUT registers, timers, and input devices in `KN24_fw.bin`.

> All screen photographs in [images/](images/) were re-encoded without `APP1`, `Exif`, or `GPS` metadata. The map screen photo from this test was strictly excluded.

## 1. Test 1: Modified `LOADING.KWI` on 4.7 GB Single-Layer DVD-R

| Loading screen after battery disconnect | `NAV. MENU` (reset to English / blue theme) | `VERSION` showing `© 2004 SUBAROM CUSTOM CODE` |
| :---: | :---: | :---: |
| ![NOW LOADING screen booting Test 1 from 4.7 GB DVD-R](images/hw-test1-loading.jpg) | ![NAV. MENU screen in English blue default theme](images/hw-test1-menu.jpg) | ![VERSION screen showing 0910, © 2004 SUBAROM CUSTOM CODE, and 2004 ver.1](images/hw-test1-version-custom.jpg) |

### Build, layout, and burn reproduction

All generated artifacts stay strictly under gitignored `data/build/`:

```powershell
Set-Location tools/kwi-inspect
go run . patch-test1 ../../data/extracted/LOADING.KWI ../../data/build/LOADING-test1.KWI
go run . progblock ../../data/build/LOADING-test1.KWI
go run . optical ../../data/build/LOADING-test1.KWI
Set-Location ../kiwi-inspect
go run . build-test-dvdr ../../data/SubaROM/subaru-navi.iso ../../data/build/LOADING-test1.KWI ../../data/build/subarom-test1-dvdr.iso
Set-Location ../kwi-inspect
go run . disc-trace ../../data/build/LOADING-test1.KWI ../../data/build/subarom-test1-dvdr.iso
```

Verified image properties:
- **Output image:** `data/build/subarom-test1-dvdr.iso` (`3,341,895,680` bytes, `1,631,785` sectors of `2,048` bytes)
- **SHA-256:** `6D878539D3D0C29A3FFECB7FBA5FE43A1441803E014EB2BC834B5FCE1BB95DC0`
- **MD5:** `64690A0C6D27258AC4D8F319BE35A8B5`
- **Dual-format filesystem layout:** ISO 9660 PVD (`LBA 16`), Joliet SVD (`LBA 17`), UDF VRS (`LBA 19..21`), MVDS/RVDS Partition Descriptors (`LBA 34`, `LBA 50`, `partStart=257`, `partLen=1,631,527`), LVID (`LBA 64`), Primary AVDP (`LBA 256`), Secondary AVDP (`LBA 1,631,784`), and patched `LOADING.KWI` (`44,550,144` bytes) kept at factory `LBA 1018`.
- **Included data:** `LBA 0..1,631,630` (complete `LOADING.KWI`, `ALLDATA.KWI`, `STDVCE.KWI`, `HWMAP.KWI`, `DICVCE56.KWI`, `KGRPDAT.KWI`, `PCT2MAN.KWI`, `PCT2DAT.KWI`, `KPCT2DT.KWI`, `METADATA.KWI`, `SPEC.KWI`, `VERSION.TXT`, `INDEXDAT.KWI`). Omitted to fit 4.7 GB DVD-R: `STDKIR.KWI`, `IDX/`, `VIRTUAL0.DAT`, `VIRTUAL1.DAT` (their original directory entries remain in the copied root/UDF directory sectors pointing past `LBA 1,631,784`, and `LVID` updates `SizeTable[0]` with `FreeSpaceTable[0]` already `0`).
- **Patched strings & code in `patch-test1` ([tools/kwi-inspect/patch.go](../tools/kwi-inspect/patch.go)):** replaces `"2004 KENWOOD CORPORATION"` with `"2004 SUBAROM CUSTOM CODE"` plus 4 German disc-error strings (`"SubaROM OK! ..."`), and installs the 6-instruction inline `"DOOM"` patch at `fw+0x4F10C8` in both `KN24` and `KN26`.
- **Checksum verification:** `8/8` `Program Block` headers (`sum32BE`) and `64/64` in-range flash blocks (`32/32` each in `KN24` and `KN26`) passed `kwi-inspect progblock`.
- **Burn command (macOS 10.5.x):**
  ```sh
  hdiutil burn -speed 4 -verifyburn ~/Desktop/subarom-test1-dvdr.iso
  ```

### On-device observations

1. **Single-layer 4.7 GB DVD-R accepted & patched firmware booted:** After battery disconnect, the internal Boot ROM loaded `LOADING-test1.KWI` from the DVD-R, ran through the `NOW LOADING` progress bar, and booted normally into the UI showing `© 2004 SUBAROM CUSTOM CODE` on the `VERSION` screen (`0910`, `2004 ver.1`). This confirms on real hardware that updating the `Program Block` `sum32BE` checksums in [tools/kwi-inspect/patch.go](../tools/kwi-inspect/patch.go) satisfies the Boot ROM with no signature or hidden checksum blocking the patched payload regions (`fw+0x4F10C8` and the 5 patched strings; unpatched headers/regions remain untested).
2. **Why `0910` did not change to `DOOM`:** The 6-instruction inline MIPSEL patch at `fw+0x4F10C8` (writing `"DOOM"` via `swr`/`swl`) resides inside a secondary `0x3E09` event handler referencing `0xB88080C8`. Static scanning of `KN24_fw.bin` shows that the **sole** reader of the RAM version word `0x80016818` (`"0910"`) displayed by `VERSION` is `fw+0x0D346FC` (`0x49E036FC`). Consequently, while custom text in the patched firmware is verified running, direct proof of modified MIPSEL instruction execution on the `VERSION` screen remains pending a patch targeting `fw+0x0D346FC`.
3. **Map layer distortion (text summary only; image excluded):** On the truncated 3.34 GB disc, UI overlay controls (`21:12`, `100m`, `Menu`) rendered sharply while the underlying map area displayed corrupted pixel noise. This is consistent with a separate hardware map framebuffer plane composited beneath the UI overlay; whether the distortion is caused by the omitted disc assets (`STDKIR.KWI`, `IDX/`, `VIRTUAL0.DAT`/`VIRTUAL1.DAT`) or uninitialized map VRAM remains unverified until tested against a hot-swapped original DVD.
4. **Volatile settings reset:** The battery disconnect reset volatile RAM user preferences to English language and the blue factory default theme.

## 2. Static `ATAPI` `0xAD` & Reload Path Findings (`KN24_fw.bin`)

### `ATAPI` (`Ver41C1`, `fw+0x15A000`, VA `0x37200000`, size `0x4800`)

- Full instruction and byte scan found `0xAD` (*READ DVD STRUCTURE*) in only two places:
  - `0x37203784` (`ATAPI+0x3784`): generic CDB packet builder `0x372032F8`
  - `0x37202E04` (`ATAPI+0x2E04`): transfer-length `0x16` quirk for drive model `0`/`1` inside `0x37202A44`
- No direct caller inside `ATAPI` invokes `0xAD`, `0x43`, `0x42`, or `0x25` (the packet builder `0x372032F8` itself remains live for other opcodes). All 18 direct `jal 0x37202A44` call sites in `ATAPI` use ATAPI/ATA opcodes `0x00`, `0x03`, `0x12`, `0x1B`, `0x2B`, `0xA8`, `0xBD`, `0xDA`, `0xDE`, plus ATA commands `0x08`, `0x90`, and `0xEF` (*SET FEATURES* at `ATAPI+0x429C`/`+0x42AC`); `+0x135C`, `+0x13AC`, and `+0x14BC` load arguments earlier in their functions. External indirect callers were not exhaustively audited.
- `ATAPI+0x134C` subtracts `150` from the LBA for `READ(12)` (`0xA8`), canceling the `+150` added at `CDFILE+0x2120`.
- Conclusion: running `KN24_fw.bin` contains no software CD-vs-DVD gate via `0xAD`. Rejection of the earlier CD-R probe (`cd-probe.iso`) is hypothesized (not yet measured on hardware) to originate in the optical drive hardware/firmware itself.

### `LOADING.KWI` inspection & software reload candidate

- `0x49E036B4` (`fw+0x0D346B4`) reads running RAM words at `0x80016818` and `0x80016810`, reads a Boot-ROM halfword at `0x9FC0FFF2`, reads the disc `LOADING.KWI` version into `0xD9901EF4`, and passes status via event `0x3E09` (`fw+0x4F1078`). It does **not** reload firmware itself.
- A candidate software reboot / reload routine was located at `fw+0x0BC1B94..0x0BC1BE8`: it clears 4 bytes at `0x80016800` and writes `0xAA551234` to `0x800E4400` (`fw+0x0BC1BC8..0x0BC1BD4`). Behavior on real hardware is **unverified**.

## 3. Hardware Platform Survey for Native Homebrew / DOOM (`KN24_fw.bin`)

All offsets and addresses below are directly observed in `KN24_fw.bin` (`MIUT` module table from `kwi-inspect miut`):

### Display, VRAM & CLUTs (`GiOS`, `fw+0x160000`, VA `0x37300000`, size `0x3C800`)

- **Native resolution:** `400 × 240` (matches `GraphicDB` `img0` header `0x83C..0x83F`; confirmed by `GiOS+0x29D14` `slti 400`, `+0x29D28` `slti 480`, and `+0x29E3C` `slti 240`).
- **Line stride table (`GiOS+0x29D14..0x29D34`):**
  - Width `< 400`: stride `0x148` (`328`)
  - Width `400..479`: stride `0x1A0` (`416`)
  - Width `>= 480`: stride `0x1F0` (`496`)
- **Framebuffer transfer (`GiOS+0x302FC..0x30368`):** clears/transfers `0x30C00` bytes (`199,680 = 416 × 240 × 2`) starting at base `0xA3100000`.
- **Graphics controller MMIO:** base `0xAF0F0000` (control/status `0x0000..0x0040`, where `0xAF0F0030` receives `0xA3000000` at `GiOS+0x29F24`; layer/window registers `0xAF0F0200..0xAF0F0238`).
- **Hardware CLUTs (`GiOS+0x05684` & `+0x3037C..0x3041C`):** four 256-entry palettes (`0x800` bytes each, 8-byte entry stride) at `0xAF0F8000`, `0xAF0F8800`, `0xAF0F9000`, and `0xAF0F9800`. The routine at `GiOS+0x3037C` packs each 24-bit RGB CLUT word into an **RGB565-layout** 16-bit value: `((word & 0x00F80000) >> 8)` (bits `15..11`), `((word & 0x0000F800) >> 5)` (bits `10..6`), `((word & 0x000000F8) >> 3)` (bits `4..0`), ORed with `((word | 0x80000000) >> 26)` (forcing bit `5` = `1` and ORing source bits `30..26` into bits `4..0`).
- **Uncached KSEG1 VRAM region:** `0xA3000000..0xA33FFFFF` (observed references: `0xA3000000`, `0xA3100000`, `0xA3200000`, `0xA3220000`, `0xA3230000`, `0xA3290000`, `0xA32B0000`, `0xA32E0000`).

### System Timer (`EVTIMER`, `fw+0x002000`, VA `0x30000000`, size `0x800`)

- Periodic tick decrement of `5` ms observed at `EVTIMER+0x0480` (`addiu $v1, $v1, -5`).
- Active linked-list head at `0x68100000`; 64 timer slots (`0x1C` bytes each) starting at `0x68100004`.
- 7 exported entry points listed in module header `+0x05C..+0x074`.

### Touchscreen, Switches & Device Paths (`SwM`, `fw+0x208000`, VA `0x38500000`, size `0x5000`)

- **Observed `/dev/` paths in `KN24_fw.bin`:** `/dev/tab2/C` (`fw+0x020CDC0`, referenced by pointers at `SwM+0x0784` and `SwM+0x0790`), `/dev/hit64/1` (`fw+0x057E610`), `/dev/cd/cd1/slot0/`, `/dev/rs232c`, `/dev/com1`, `/dev/avc422`, and `/dev/avc_lan/*`.
- **Named switch strings (`SwM+0x4C70..+0x4E5F`):** `TenKey0`..`TenKey9`, `F-1`..`F-8`, `Cursor`, `OPEN`, `TILT`, `WIDE`, `DISP`, `VOL-UP`, `VOL-DOWN`, `DVD-EJECT`, `DIAG(Service)`, `Diag(Factory)`.

### Memory Allocator (`MEMORY`, `fw+0x003000`, VA `0x30200000`, size `0x5000`)

- Exported allocator table at `+0x0CC..+0x108` (`16` entries dispatched via `MEMORY+0x0110`).

### Open / Unverified Items for DOOM Port

- Patching `fw+0x0D346FC` (`0x49E036FC`) to confirm dynamic MIPSEL code execution on the `VERSION` readout.
- Hot-swap test of the original DVD while `Test 1` RAM firmware is active, to confirm whether map-plane corruption is purely from omitted DVD files.
- Exact `/dev/tab2/C` touch packet format and coordinate scaling.
- Active framebuffer page-flip and layer-visibility register sequence under `0xAF0F0000..0xAF0F0238`.
- Audio output driver path and available free RAM budget.
- On-device test of the candidate software reload routine at `fw+0x0BC1B94`.
