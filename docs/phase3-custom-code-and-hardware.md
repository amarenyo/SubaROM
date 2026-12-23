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
- **Verified pixel format & byte stride (`GiOS+0x30594..+0x306A4`):** row stride is **`0x340` (`832` bytes = `416 × 2` bytes/pixel)** in the 16-bit sprite-drawing routine (`sh`). **On-device Test 2 update:** active display scanout of `0xA3100000` on hardware was observed in **8-bit indexed CLUT mode (`1 byte/pixel`, `416` bytes/line)** using the hardware CLUTs (`0xAF0F8000..0xAF0F9800`); see Section 6.
- **Graphics controller MMIO & 4 double-buffered layers:**
  - CRTC init (`GiOS+0x29EC4..+0x29F2C`): `0xAF0F0000 = 0x502C0708`, `0xAF0F0008 = 0x01FB0106`, `0xAF0F0010 = 0x00250002`, `0xAF0F0028 = 0`, `0xAF0F0030 = 0xA3000000`, `0xAF0F0100 = 0`, `0xAF0F0400 = 0`.
  - Layer enable register: `0xAF0F0020` (`GiOS+0x2BC7C`).
  - 4 double-buffered layer register pairs at `0xAF0F0200..0xAF0F0238` (shadow RAM `0x68405544..0x6840556C`, updated in `GiOS+0x2A514..+0x2A5B0` and `GiOS+0x2BB14..+0x2BC7C`).
  - 8 hardware window descriptors at `0xAF0F2000..0xAF0F2E00` (table at `GiOS+0x055AC..+0x055D0`: `0x2000, 0x2200, 0x2400, 0x2600, 0x2800, 0x2A00, 0x2C00, 0x2E00`), initialized at `GiOS+0x29F40..+0x29F88` with origin `0x002E0012`, end/size `0x01DC0101`, and pixel stride `0x1A0` (`416`).
- **Hardware CLUTs (`GiOS+0x05684` & `+0x3037C..0x3041C`):** four 256-entry palettes (`0x800` bytes each, 8-byte entry stride) at `0xAF0F8000`, `0xAF0F8800`, `0xAF0F9000`, and `0xAF0F9800` (initialized to `0x80000000` at `GiOS+0x29F9C..+0x29FBC`). The routine at `GiOS+0x3037C` packs each 24-bit RGB CLUT word into an **RGB565-layout** 16-bit value: `((word & 0x00F80000) >> 8)` (bits `15..11`), `((word & 0x0000F800) >> 5)` (bits `10..6`), `((word & 0x000000F8) >> 3)` (bits `4..0`), ORed with `((word | 0x80000000) >> 26)` (forcing bit `5` = `1` and ORing source bits `30..26` into bits `4..0`).
- **Uncached KSEG1 VRAM region:** `0xA3000000..0xA33FFFFF` (observed references: `0xA3000000`, `0xA3100000`, `0xA3200000`, `0xA3220000`, `0xA3230000`, `0xA3290000`, `0xA32B0000`, `0xA32E0000`).

### System Timer (`EVTIMER`, `fw+0x002000`, VA `0x30000000`, size `0x800`)

- Periodic tick decrement of `5` ms observed at `EVTIMER+0x0480` (`addiu $v1, $v1, -5`).
- Active linked-list head at `0x68100000`; 64 timer slots (`0x1C` bytes each) starting at `0x68100004`.
- 7 exported entry points listed in module header `+0x05C..+0x074`.

### Hard Switches, Touch & Device Paths (`SwM`, `fw+0x208000`, VA `0x38500000`, size `0x5000`)

- **Observed `/dev/` paths in `KN24_fw.bin`:** `/dev/tab2/C` (`fw+0x020CDC0`, referenced by pointers at `SwM+0x0784` and `SwM+0x0790`), `/dev/hit64/1` (`fw+0x057E610`), `/dev/cd/cd1/slot0/`, `/dev/rs232c`, `/dev/com1`, `/dev/avc422`, and `/dev/avc_lan/*`.
- **`SwM` serial button packet parser (`SwM+0x3184..+0x331C`):** `SwM` handles discrete hard switches (`"ON__"`, `"OFF_"`, callback `0x38500FF8` / `0x38501F2C` / `0x38503098`), expecting 7-byte packets starting with `0x09, 0x01`:
  - `byte[2..4]`: key-group/state + 16-bit BE key code (`(byte[3] << 8) | byte[4]`)
  - `byte[5]`: matches `byte[2]`; `byte[6]`: bitwise complement (`~byte[2] & 0xFF`)
  - All-release frame: `0x09, 0x01, 0x00, 0x00, 0x00, 0x00, 0xFF`
  - **Note:** Touchscreen X/Y coordinate decoding was not found inside `SwM`; the kernel task/symbol table at `fw+0x14CBB40..0x14CBE60` lists separate `TAB2`, `TAB2SW`, `TAB2BEEP`, `BEEP`, and `AudioApp` entries (exact touch coordinate path remains to be traced).
- **Named switch strings (`SwM+0x4C70..+0x4E5F`):** `TenKey0`..`TenKey9`, `F-1`..`F-8`, `Cursor`, `OPEN`, `TILT`, `WIDE`, `DISP`, `VOL-UP`, `VOL-DOWN`, `DVD-EJECT`, `DIAG(Service)`, `Diag(Factory)`.

### Memory Allocator (`MEMORY`, `fw+0x003000`, VA `0x30200000`, size `0x5000`)

- Exported allocator table at `+0x0CC..+0x108` (`16` entries dispatched via `MEMORY+0x0110`).

### `fw+0x0D346FC` Version Hook & Free Flash/RAM Space (`KN24` & `KN26`)

- **`fw+0x0D346E8..+0x0D34730`** is byte-for-byte identical in both `KN24_fw.bin` and `KN26_fw.bin`; `fw+0x0D346FC` holds `lw $t7, 0x6818($at)` (`0x8C2F6818`), loading the running `"0910"` version word from `0x80016818`.
- **Uniform `0xFF` empty flash blocks (identical in `KN24` and `KN26`, total `2,195,456` bytes / `2.09 MB`):**
  - `b=03`: `fwOff=0x02B0000`, `flash=0x003FE000`, `958,464` B (`0x0EA000`)
  - `b=07..09` (contiguous): `fwOff=0x05BA000..0x069D000`, `flash=0x00708000..0x007EB000`, `929,792` B (`0x0E3000`)
  - `b=12`: `fwOff=0x0733000`, `flash=0x00881000`, `307,200` B (`0x04B000`)
  - Tail after `b=31`: `fwOff=0x14DA000`, `100,352` B (`0x018800`)
- Additional large trailing `0xFF` gaps exist inside `KN24` blocks (e.g. `b=02` `668 KB`, `b=04` `838 KB`, `b=17` `646 KB`, `b=29` `534 KB`), providing ample already-mapped space for C payloads.

## 4. Hardware Architecture (Kenwood FVZ201ELF2 / FVZ201ERF2, Board `W02-3398-15`)

Verified cross-referencing the factory service manual (`B53-0081-00`, Subaru Genuine — not stored in the repository) against `KN24_fw.bin` and `KN26_fw.bin`:

- **Model & Drive:** Subaru Genuine `FVZ201ELF2` (`86271AG010`, LHD) / `FVZ201ERF2` (`86271AG030`, RHD), Navi board `W02-3398-15`, optical mechanism `DVS-3030` (`X92-4750-00`).
- **Memory Subsystem:**
  - **64 MB SDRAM:** `IC752–IC755` = `4 × HY57V281620HCI` (128 Mbit / 16 MB each, 64-bit bus `SDRAMD00..63`, `KSEG0 0x80000000..0x83FFFFFF`; uncached KSEG1 VRAM window `0xA3000000..0xA33FFFFF`).
  - **512 KB Battery-Backed SRAM:** `IC781` = `M5M5V416BTP70H` (note: service manual p. 3 contains a typo listing "512MB"; block diagram p. 2 and schematic p. 22 confirm `512 KB` 4 Mbit SRAM) with `BAT101` backup and `32.768 kHz` RTC crystal `X702`.
  - **2 MB NOR Flash Boot-ROM:** `IC784` = Fujitsu `MBM29LV160BE-90` (bottom-boot, 90 ns, mapped at `0x9FC00000`).
- **Firmware-to-SDRAM Mapping:** Verified from `Program Block` headers and the kernel `b31` TLB `EntryLo` table at `0x80011C00`:
  - `KSEG0 = 0x80000000 + flash = 0x80000000 + fwOff + 0x0014E000`.
  - Empty uniform-`0xFF` flash block `b=03` (`fwOff = 0x02B0000`, `flash = 0x003FE000`, size `0x0EA000` / `958,464` bytes, identical in `KN24` and `KN26`) maps directly to `0x803FE000..0x804E7FFF`.
- **Hardware Watchdog & Power Retention:**
  - `IC106` (`MB89935B` power/reset MCU) Pin 12 (`P36/WDP`) monitors `IC701` (`CORE1`) `PIOE14`; normal operation requires the logic level to reverse within **`300 ms`**. Verified in kernel `b31` (`0x800013E0..0x80001400`) as `0xAF000086` bit 14 (`0x4000`, direction register `0xAF00008E`).
  - `IC106` Pin 15 (`SDCKE`) holds SDRAM in self-refresh across ignition OFF. A pinhole `RESET` switch (`S2`) sits beside `EJECT` on the front panel of the navigation computer.
- **Video, Display Serial I/O & Audio:**
  - SoC `IC701` (`CORE1`, `12.080964 MHz` resonator `X701`) outputs 18-bit digital RGB666 (`R2..R7`, `G2..G7`, `B2..B7`) + `DCK`/`HSYNC`/`VSYNC` to Sony `CXA2106R` RGB encoder (`IC641`), driving analog RGB + CSYNC to the display (`J1`).
  - `GiOS` copies shadow layer registers `0x68405544..0x6840557C` to hardware MMIO `0xAF0F0200..0xAF0F0268` and layer enable `0xAF0F0020`.
  - Front buttons and touchscreen events travel over serial `DISP-TX`/`DISP-RX` (`J1` pins 10/11 → `CORE1` `PE6`/`PE7`).
  - Analog audio/beep outputs (`AUDOUT-L/R`, `ACTIVE SP`, beep stage `T307`/`T309`) support ADPCM playback (`Voice Output Test`).
- **Built-in Service Diagnostics:** Hold top-center of `MENU` (or "Please insert a Map DVD") for ≥5 seconds, then enter factory PIN **`014220`** (stored in `UDM00` at `fw+0x00D2668`; PIN comparison `jal` located in module `0x4C400000` at `fw+0x0FBB31C` in `KN24` and `fw+0x0FBB32C` in `KN26`).

## 5. Verified Host MIPSEL C Cross-Compilation Toolchain

- Installed via `winget install --id zig.zig -e` (**Zig `0.17.1`**, portable; used instead of the ~4 GB LLVM MSI after an initial disk-space error on `C:`).
- Verified freestanding 32-bit MIPSEL build pipeline (no external runtime/stdlib needed):
  ```powershell
  zig cc -target mipsel-freestanding-none -mcpu=mips2 -msoft-float -mno-abicalls -fno-pic -O2 -ffreestanding -fno-builtin -c test.c -o test.o
  zig ld.lld -T link.ld test.o -o test.elf
  zig objcopy -O binary test.elf test.bin
  ```
- Smoke test emitted clean O32 little-endian MIPSEL instructions (`lui`/`ori`/`swl`/`swr` storing `"DOOM"`, `sw` MMIO write, `jr $ra`). For raw flat payloads without ELF metadata sections, discard `*(.reginfo*) *(.MIPS.abiflags*) *(.pdr*) *(.eh_frame*) *(.comment*)` in `link.ld`.

## 6. Test 2: Combined C Payload & Hardware Playground (`subarom-test2-dvdr.iso`)

| `VERSION` showing `DOOM` + `© 2004 SUBAROM TEST 2 DOOM` | `PARTS INFORMATION` showing `NAVI: DOOM` | `PIN 014220/666666` live C VRAM playground (8-bit CLUT proof) |
| :---: | :---: | :---: |
| ![VERSION screen showing DOOM and © 2004 SUBAROM TEST 2 DOOM](images/hw-test2-version-doom.jpg) | ![PARTS INFORMATION screen showing NAVI DOOM, LOADER 1804, DVD 2.85](images/hw-test2-parts-doom.jpg) | ![PIN playground screen showing 8-bit CLUT scanout of custom C framebuffer](images/hw-test2-playground-clut.jpg) |

Verified Test 2 build artifacts (under gitignored `data/build/`):
- **Payload binary:** `data/build/test2/test2.bin` (`10,600` bytes / `0x2968`, `.bss = 0`, `FPU = 0`, `syscall/break = 0`)
- **Patched `LOADING.KWI`:** `data/build/LOADING-test2.KWI` (`44,550,144` bytes, **8/8 headers** & **64/64 flash blocks PASS `sum32BE`**, SHA-256 `2DBB88645F777936786CE1C88852B3CC3F4D90E66851B6A66FCF7CA55C25E4DA`)
- **Output image:** `data/build/subarom-test2-dvdr.iso` (`3,341,895,680` bytes, `1,631,785` sectors, SHA-256 `10D49304B0C56A70CA1EB8731CD47B6F7BC62C6879EC2C70D6A32F74E043769C`; `LOADING.KWI` at LBA `1018` matches `LOADING-test2.KWI` bit-for-bit)

Source files live in `tools/kwi-inspect/payloads/test2/` (`link.ld`, `entry.S`, `test2.c`); compiled binaries and patched images stay strictly under gitignored `data/build/`:

- **Payload Placement:** Linked at `KSEG0 0x80400000` inside uniform-`0xFF` flash block `b=03` (`fw+0x02B2000`, `size <= 0x20000`). Entry jump table at `0x80400000` (`entry_pin_hook`) and `0x80400008` (`entry_version_hook`).
- **Scratch Buffers in `b=03` KSEG0 RAM:**
  - `0x80420000` / `0x80452000`: VRAM backups (`416 × 240 × 2 = 199,680` bytes each) for up to 2 unique uncached VRAM targets (`0xA3100000` + active layer from `0x68405544..0x68405560` or `0xA3000000`).
  - `0x80484000`: cached RGB565 backbuffer (`416 × 240` `uint16_t`).
- **Hooks Installed by `kwi-inspect patch-test2` ([tools/kwi-inspect/patch_test2.go](../tools/kwi-inspect/patch_test2.go)):**
  - **`VERSION` Hook (`fw+0x0D346FC` → trampoline `fw+0x0D35A80`, VA `0x49E04A80`, identical in `KN24` & `KN26`):** calls `0x80400008`, which reads `*(volatile uint32_t *)0x80400000` and returns `0x4D4F4F44` (`"DOOM"` LE) into `$t7` while preserving all caller registers.
  - **`Enter Diag PIN` Hook (`fw+0x0FBB310` `KN24` / `fw+0x0FBB320` `KN26`):** redirects the 6-byte PIN compare to `0x80400000`:
    - `014220` (or any other PIN matching `expected[0..5]`): returns `0` → opens factory `ON-SCREEN DIAGNOSTICS`.
    - `666666`: runs interactive `subarom_playground()` (~450 frames with `PIOE14` watchdog feed, 8 RGB565 color bars, `320×200` DOOM frame brackets, integer DDA 3D raycaster, live CP0 Count / `GiOS` / `SwM` / `PIOE` / 64 MB SDRAM probe telemetry, then restores VRAM and returns `1` cleanly to `Enter Diag PIN`).
    - `999999`: clears `0x80016800` / `0xA0016800`, writes `0xAA551234` to `0x800E4400` / `0xA00E4400`, and stops toggling `PIOE14` so `IC106`'s `300 ms` watchdog triggers a clean reset & DVD reload.
  - **Exact-length UI strings (unique `count == 1` in both `KN24` and `KN26`):**
    - `"2004 KENWOOD CORPORATION"` → `"2004 SUBAROM TEST 2 DOOM"`
    - `"Enter Diag PIN..."` → `"PIN 014220/666666"`
    - `"Bitte eine Karten-DVD einlegen."` → `"SubaROM T2! Karten-DVD einlegen"`

### Build & verification commands

```powershell
$zig = "$env:LOCALAPPDATA\Microsoft\WinGet\Links\zig.exe"
New-Item -ItemType Directory -Force data\build\test2 | Out-Null
& $zig cc -target mipsel-freestanding-none -mcpu=mips2 -msoft-float -mno-abicalls -fno-pic -O2 -ffreestanding -fno-builtin -c tools\kwi-inspect\payloads\test2\entry.S -o data\build\test2\entry.o
& $zig cc -target mipsel-freestanding-none -mcpu=mips2 -msoft-float -mno-abicalls -fno-pic -O2 -ffreestanding -fno-builtin -c tools\kwi-inspect\payloads\test2\test2.c -o data\build\test2\test2.o
& $zig ld.lld -T tools\kwi-inspect\payloads\test2\link.ld data\build\test2\entry.o data\build\test2\test2.o -o data\build\test2\test2.elf
& $zig objcopy -O binary data\build\test2\test2.elf data\build\test2\test2.bin

Set-Location tools\kwi-inspect
go run . patch-test2 ..\..\data\extracted\LOADING.KWI ..\..\data\build\test2\test2.bin ..\..\data\build\LOADING-test2.KWI
go run . progblock ..\..\data\build\LOADING-test2.KWI
Set-Location ..\kiwi-inspect
go run . build-test-dvdr ..\..\data\SubaROM\subaru-navi.iso ..\..\data\build\LOADING-test2.KWI ..\..\data\build\subarom-test2-dvdr.iso
```

### On-device Test 2 observations

1. **Live Zig-compiled MIPSEL C execution confirmed (`KSEG0 0x80400000`, block `b=03`):**
   - `VERSION` displayed **`DOOM`** (computed dynamically by `subarom_version_hook()` after reading `*(volatile uint32_t *)0x80400000`) and **`© 2004 SUBAROM TEST 2 DOOM`**.
   - Factory diagnostics (`014220`) remained fully functional: `ON-SCREEN DIAGNOSTICS` showed `S/W ver : DOO 12/06/04` (`Map ver : EU V 02.02.12`) and `PARTS INFORMATION` showed **`NAVI: DOOM`**, `LOADER: 1804`, `DVD: 2.85`, `FORMAT VERSION KIWI01-22-00`, `DATA VERSION 04/12/13/01`.
2. **Direct VRAM rendering, live timer & watchdog stability confirmed (`PIN 666666`):**
   - Entering `666666` executed all `450` frames of the C playground (~10 s, ~45 FPS; live CP0 Count deltas observed at `DT: 8AAA`/`9AAA`/`8AA5` without any watchdog reset), then restored the PIN screen cleanly on exit.
3. **Critical display discovery — native 8-bit indexed CLUT scanout mode:**
   - Writing 16-bit (`832` B/line) pixels to `0xA3100000` produced 2× horizontally stretched, even/odd line-interleaved yellow/black text (`TEST 2 FVZ201ELF2`, `SUBARO`, `CYGRN`, `MAGLU`, `YERED`). This proves the active display layer at `0xA3100000` is scanned out in **8-bit indexed CLUT mode (`1 byte/pixel`, `416` bytes/line)** using the 24-bit RGB hardware CLUTs (`0xAF0F8000..0xAF0F9800`), while the top ~88 px (`PIN 014220/666666`) remained on an upper opaque UI layer.
   - This directly matches DOOM's native 8-bit `PLAYPAL` renderer (`99,840` B/frame vs. `199,680` B/frame).
4. **Software reload without battery disconnect (`PIN 999999`):**
   - Entering `999999` cleared `0x80016800` and stopped feeding `PIOE14` in the foreground loop; because CPU interrupts remained enabled, the background timer ISR kept feeding the watchdog until ignition was cycled OFF → ON, at which point the unit reloaded fresh from DVD **without disconnecting the battery**. Disabling interrupts (`mtc0 $zero, $12`) before the spin loop is expected to trigger an immediate `300 ms` watchdog reset.

### Open / Unverified Items for DOOM Port

- Full-screen 8-bit CLUT takeover (disabling/clearing upper UI layer via `0xAF0F0020` and loading DOOM's 256-color `PLAYPAL` into `0xAF0F8000..0xAF0F9800`).
- Immediate `999999` watchdog reset by disabling interrupts (`mtc0 $zero, $12`) before halting `PIOE14`.
- Hot-swap test of the original DVD while custom RAM firmware is active, to confirm whether map-plane corruption is purely from omitted DVD files.
- Tracing `TAB2` touchscreen X/Y coordinate packets (outside `SwM`'s hard-button parser) and on-screen touch controls for DOOM.
- Audio output driver path (`BEEP` / `TAB2BEEP` / `AudioApp` listed in `fw+0x14CBB40..0x14CBE60`) and exact free heap range inside the 64 MB SDRAM.

---

## Phase 4: Native Playable DOOM Build (`patch-doom`, v2 Hardware-Verified / v3 Ready)

Using the verified `Test 2` execution primitive (`b=03` `KSEG0 0x80400000`, `8-bit indexed CLUT` scanout, `PIOE14` watchdog, and `PIN 999999` soft-reload), a freestanding `doomgeneric` port with embedded Shareware `DOOM1.WAD` v1.9 booted live on hardware in **v2** and has been upgraded to **v3** (read-only active VRAM discovery, partial-viewport flushing, native `CORE1` 12-bit `DOUT0` Ping-Pong DMA sound driver, and multi-channel UART sniffer) under `tools/kwi-inspect/payloads/doom/`.

### Hardware Test Record: v1 & v2

- **v1 (`PIN 666666`):** Executed bare-metal DOOM for 52+ s with zero watchdog reset, confirming `mtc0 $zero, $12` + `PIOE14` feeding. Black screen with ~10 px top strip was caused by `take_over_display_fullscreen()` failing to match `W+0x28`, disabling all 7 real windows, and writing to the wrong buffer (`0x80100000`).
- **v2 (`LOADING-doom.KWI` SHA-256 `E4964B48E25A8660AAC7780931344689A373824C882DBD5E8E791BE80E41809E`):** **First real hardware DOOM boot verified.**
  - After DVD spin-up finished, the loader inflated `DOOM1.WAD` (~3.5 s), displayed the 256-color DOOM title screen (`FPS:28`), and ran the full attract demo (`PICKED UP A SHOTGUN`, `ARMOR BONUS`, `SHOTGUN SHELLS`, `A MEDIKIT`, red hurt-flash, `id SOFTWARE` credits) at **14–16 FPS** with zero watchdog reset.
  - **Root cause of screen wrap:** Output was shifted `320 px` right and `78` rows down (`78 × 416 + 320 = 32,768 B = 0x8000`), showing the active 8-bit CLUT buffer was **`0xA30F8000`** (`32 KB` before hardcoded `0xA3100000`). The PIN dialog and Back button recolored live with DOOM's `PLAYPAL` because they share the same CLUT buffer.
  - **Root cause of "too early" black screen:** Triggering `PIN 666666` before the DVD stopped spinning booted DOOM cleanly and changed the CLUT palette, but wrote to a non-displayed `GiOS` double-buffer page.
  - **UART observation:** Channel `U2` (`0xAF043040`) streamed continuously (`24011DFF`, `0101011D`, bottom-right taps `011D01FC` / `01FC011D`), overwriting any other channel in the single-channel v2 telemetry bar.

### Embedded Layout & Memory Map (v3, Identical `0xFF` Regions in `KN24` & `KN26`)

| Region | Firmware Offset | KSEG0 / SDRAM Address | Size / Usage |
| --- | --- | --- | --- |
| `DOOM_CODE` (`b=03`) | `fw+0x02B2000..0x0399FFF` | `0x80400000..0x804E7FFF` | `478,832` B (`0x74E70`, **50.4%** of `928 KB` budget) |
| `.text` | — | `0x80400000..` | `317,540` B (entry, `boot_hooks`, inflate, libc, sound, `doomgeneric`) |
| `.rodata` | — | (contiguous after `.text`) | Read-only tables & font |
| `.data` | — | VMA `0x81C80000..` | Copied from FLASH LMA during `launch_doom_baremetal` |
| `.bss` | — | VMA `0x81D00000..` | Zeroed during `launch_doom_baremetal` |
| `SWAD` header + `WAD_CHUNK0` | `fw+0x057F000..0x06E5FFF` | `0x806CD000..0x80833FFF` | `52`-byte LE header (`0x44415753`) + `1,470,412` B deflate |
| `WAD_CHUNK1` | `fw+0x03B8000..0x04EFFFF` | `0x80506000..0x8063DFFF` | `339,347` B deflate (`938,605` B spare) |
| `WAD_CHUNK2` (unused spare) | `fw+0x0A92000..0x0BBFFFF` | `0x80BE0000..0x80D0CFFF` | `1,232,896` B free |
| Inflated `DOOM1.WAD` | SDRAM | `0x81800000` | `4,196,020` B (`IWAD`, CRC32 `0x162B696A`) |
| `MEM_HEAP_BASE` | SDRAM | `0x81F00000..0x82CFFFFF` | `14 MB` coalescing heap (8-byte aligned) |
| `DMA0_BUF0` / `DMA0_BUF1` | SDRAM (uncached) | `0xA2D00000` / `0xA2D01000` | `512` × `uint16_t` ping-pong buffers (phys `0x02D00000`/`0x02D01000`) |
| `MEM_BACKBUF` | SDRAM | `0x82E00000` | `416 × 240` (`99,840` B) off-screen 8-bit CLUT framebuffer |
| Stack (`$sp`) | SDRAM | `0x82FFFFF0` | Dedicated bare-metal stack (IRQs disabled via `mtc0 $zero, $12`) |

### `CORE1` Audio Register Map (`KN24` `IO_ASIC` @ `fw+0x87000` + `B53-0081-00`)

The navigation unit uses no external audio codec: `IC701` (`CORE1`) integrates two 12-bit unsigned PCM DACs (`DOUT0` pin 285/`AF25` → `IC306` → `T305` mute → `IC301`/`IC310` → `AUD OUT L`/`R` on `CN320` pins 18/19; `DOUT1` pin 286/`AG26`).

| Register | Address | Width | Role |
| --- | --- | --- | --- |
| `DOUT0` data | `0xAF000480` | 16-bit (`sh`) | 12-bit unsigned PCM `0x0000..0x0FFF`, midscale silence `0x0800` |
| `DOUT1` data | `0xAF000482` | 16-bit (`sh`) | Secondary 12-bit DAC |
| Timer 0 period | `0xAF000280` | 16-bit (`sh`) | `87` (`959,160 / 87 = 11,024.83 Hz`, native DOOM rate) |
| Timer 0 half | `0xAF000290` | 16-bit (`sh`) | `43` |
| Timer 0 prescaler | `0xAF0002A0` | 8-bit (`sb`) | `0` |
| DMA Ch0 `buf0` / `zero` | `0xAF080400` / `0xAF080408` | 32-bit | Physical `0x02D00000` / `0` |
| DMA Ch0 `buf1` / `count` | `0xAF080600` / `0xAF080700` | 32-bit | Physical `0x02D01000` / `512` samples (~46.4 ms) |
| DMA Ch0 `ctrl/stat` | `0xAF080680` | 32-bit | `0x8580` (16-bit Mem → `DOUT0` ping-pong); bit `0x0800` = active half |

`subarom_i_sound.c` intentionally does **not** touch `PIOC` (`0xAF0000C0`/`0xAF0000C2`), leaving the active OK-beep audio mute state untouched. A 440→660 Hz startup chime is placed in `buf0` and silence (`0x0800`) in `buf1`.

### v3 Upgrades & Independent Offline Verification Summary

- **Read-only window discovery (`doomgeneric_subarom.c`):** Confirmed from `KN24` `fw+0x1655AC` / `fw+0x18DDD8..18DEB4` that `win[0..7]` live at `0xAF0F2000 + i*0x200` (`+0x28` ctrl masks top 5 bits via `sll 5; srl 5`). v3 never disables or overwrites any window, prefers active 8-bit CLUT windows (`(ctrl & 0xC0000000) == 0x80000000`) with stride `0x1A0`, deduplicates non-overlapping buffers (`|a - b| >= 99,840 B`), and falls back safely to single buffer `0xA30F8000` (avoiding overlap into `0xA3100000`).
- **Partial-viewport flushing:** Flushes only the `320×200` viewport (`64 KB` vs `99.8 KB` full frame) when HUD/telemetry are unchanged; polls `subarom_sound_poll()` & `PIOE14` watchdog every 32 rows.
- **Multi-channel UART sniffer:** Top bar displays `DOOM F:%2u V:%04X U2:%08X O%X:%08X M:%03X` (separating continuous `U2` traffic from any non-`U2` channel plus 12-bit active channel mask). Loading screen prints `W0..W3` and chosen `V` register values.
- **Host-native verification (`data/build/doom/host_test.exe`):**
  - 2-chunk RFC 1951 inflate matched `DOOM1.WAD` bit-exact (`321` progress callbacks).
  - Live 8-channel DMX SFX mixer verified: `starts=43`, `nonzero_samples=269289`.
  - Visually inspected updated `host-frame-title.png` and `host-frame-e1m1.png` (new top telemetry bar fits cleanly with room to spare).
- **Soft-float MIPSEL static audit (`doom.bin` SHA-256 `DFB8BB31BAEFA223310394A00CD34C0AF3F5D29E50B469495F6BC66677D249C8`):**
  - `478,832` B (`0x74E70`, `50.4%`, exact `__flash_end - 0x80400000 = 0x80474E70 - 0x80400000`).
  - **`0` COP1/FPU**, **`0` `syscall`**, **`0` `break`**, **`3` `mtc0 $zero, $12`**, **`0` `PIOC` (`0xAF0000C0`/`C2`) references**, **`0` boot header defects**.
- **Go synthetic unit tests:** `tools/kwi-inspect` (`18/18` PASS) and `tools/kiwi-inspect` (`32/32` PASS).
- **Patched container & ISO verification:**
  - `data/build/LOADING-doom.KWI` (`44,550,144` B, SHA-256 `C966F42A3D4D2E0A25B26AE751DF035A2AAAB4595FC9D07BA47C958BBF09AE1C`): **8/8 Program Block headers** and **64/64 flash blocks PASS `sum32BE`**; `disc-trace` verified `KN24 0910` and `"SubaROM DOOM! Karten-DVD einleg"`.
  - `data/build/subarom-doom-dvdr.iso` (`3,341,895,680` B, `1,631,785` sectors): `LBA 1018` SHA-256 matches `LOADING-doom.KWI` bit-exact; independent .NET `DeflateStream` inflate of both `KN24` (`0x4C000`) and `KN26` (`0x158A000`) `SWAD` chunks matches `DOOM1.WAD` SHA-256 (`1D7D43BE501E67D927E415E0B8F3E29C3BF33075E859721816F652A526CAC771`).

### Vehicle Burn & Test Procedure (v3, Pending Hardware Test)

```bash
# On macOS 10.5.x with a 4.7 GB DVD-R:
hdiutil burn -speed 4 -verifyburn ~/Desktop/subarom-doom-dvdr.iso
```

1. **Cold boot:** Disconnect battery briefly (or trigger `PIN 999999` + ignition cycle), insert the burned DVD-R, and wait for `NOW LOADING` and disc spin-down to finish.
2. **Confirm hook installation:** `INFO` → `VERSION` should show `0910` / `© 2004 SUBAROM DOOM  PORT ` and `DOOM`.
3. **Launch DOOM:** Enter `PIN 666666`. Note the `W0..W3` and `V` values on the loading screen, listen for the 440→660 Hz startup chime and DOOM SFX on `DOUT0`, verify centered un-wrapped framing + FPS boost, and tap screen/bezel buttons while recording `U2:<hex> O<ch>:<hex> M:<mask>` in the top bar.
4. **Instant reload:** On a normal boot, `PIN 999999` triggers an `IC106` watchdog reset (~300 ms) and reloads fresh from DVD. (While inside bare-metal DOOM, cycle ignition or press the front pinhole `RESET` button `S2`.)
