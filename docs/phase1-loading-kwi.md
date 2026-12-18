# Phase 1: `LOADING.KWI` Firmware Container Analysis

This document records the verified structure and initial binary findings for `LOADING.KWI` extracted from the preserved European navigation DVD (`464210-4771`, `2004 ver.1`).

Analysis was performed read-only using [tools/kwi-inspect](../tools/kwi-inspect/).

## Outer Container Layout (`LOADING.KWI`)

- **Total size:** `44,550,144` bytes (`21,753` × `2048`-byte sectors)
- **Hardware verification:** Confirmed on-device via the `VERSION` diagnostics screen (`© 2004 KENWOOD CORPORATION`, revision `0910`) and cold-start reload behavior after battery disconnect: `LOADING.KWI` is loaded by the internal boot ROM into battery-backed RAM (`+B` standby power) and executes from RAM without reloading on normal ignition cycles. Removing standby power resets RAM and reloads `LOADING.KWI` cleanly from DVD; see [Phase 1 on-device hardware observations](phase1-hardware-observations.md).
- **Sector 0 (`0x0000`–`0x07FF`):** Big-endian container directory:
  - `0x0000` (`uint32 BE`): Format version `0x00010000`
  - `0x0004` (`char[12]`): Manufacturer magic `"DENSO"`
  - `0x0010` (`uint16 BE`): Platform count `2`
  - `0x0014` (`2 × 64`-byte platform directory entries):
    - Entry `0`: `flags = 0x01000000`, `name = "KN24"`, `version = "0910"`
    - Entry `1`: `flags = 0x01000000`, `name = "KN26"`, `version = "0910"`
  - `0x0190` (`2 × 256`-byte sector allocation entries, `uint16 BE startSector, uint16 BE sectorCount`):
    - Platform `0` (`KN24`): `startSector = 1` (`0x0000800`), `sectorCount = 10,876` (`22,274,048` bytes)
    - Platform `1` (`KN26`): `startSector = 10,877` (`0x153E800`), `sectorCount = 10,876` (`22,274,048` bytes)
    - Exact sector sum: `1 + 10,876 + 10,876 = 21,753` sectors (`44,550,144` bytes).

## Per-Platform Layout (`KN24` and `KN26`)

Each platform starts with a `2048`-byte header (`uint32 BE size0, size1, size2, reserved`, followed by ASCII module ID `"KN240910"` or `"KN260910"`):

| Region | Offset within Platform | Size (bytes) | Description |
| --- | --- | ---: | --- |
| Inner header | `0x0000000` | `2,048` | Sizes (`size0`, `size1`, `size2`), `reserved = 0`, ASCII module ID |
| `img0` | `0x0000800` | `153,600` | Graphic slot 0 (identical between `KN24` and `KN26`) |
| `img1` | `0x0026000` | `153,600` | Graphic slot 1 (identical between `KN24` and `KN26`) |
| `fw` | `0x004B800` | `21,964,800` | Main firmware / flash image (`10,725` sectors; `0xFF`-padded sparse blocks) |

### Verified Checksums (SHA-256)

| Target / Slice | `KN24` | `KN26` |
| --- | --- | --- |
| Full platform (`22,274,048` bytes) | `3255fb87dc5563ca93cfb7591692504312d4e0e30005ff89b492595500d29093` | `322d54e3abc12e9b5d25802eea2eacd478a174402a7b7dffd623e5f41bf74a15` |
| `img0` (`153,600` bytes) | `f2f55af967cb329626bd00fe5d534c7cac9d6e5eb4cc2b7c1eb78c86a76096cf` | `f2f55af967cb329626bd00fe5d534c7cac9d6e5eb4cc2b7c1eb78c86a76096cf` |
| `img1` (`153,600` bytes) | `f2f55af967cb329626bd00fe5d534c7cac9d6e5eb4cc2b7c1eb78c86a76096cf` | `f2f55af967cb329626bd00fe5d534c7cac9d6e5eb4cc2b7c1eb78c86a76096cf` |
| `fw` (`21,964,800` bytes) | `5b62287eff7b33aa700b20d6a00274bfbd0efd931b2f4fd2c5a9ac662785fa1e` | `88a3777856c7a2e29ffde6cc1ebbc77b7d2d08048c3bf8c5b0faec7d899ad4f7` |

## Firmware Payload (`fw`) Findings

### 1. Processor Architecture: 32-bit Little-Endian MIPS (`MIPSEL`)
Raw machine code across the firmware modules uses standard 32-bit little-endian MIPS instruction encoding, including function prologues, PIC `$gp` setup, `jal` calls, and `jr $ra` returns. Examples directly observed in `KN24_fw.bin`:

- `fw+0x005E800`: `F8 FF BD 23` / `00 00 BF AF` / `04 00 BC AF` / `01 6C 1C 3C` / `90 AE 9C 27` (`lui $gp, ...; addiu $gp, $gp, ...`)
- `fw+0x0C01000`: `F8 FF BD 27` (`addiu $sp, $sp, -8`), `04 00 BF AF` (`sw $ra, 4($sp)`), `08 00 E0 03` (`jr $ra`), `08 00 BD 27` (`addiu $sp, $sp, 8`)
- `fw+0x0BBF000`: `00 49 0D 3C 70 16 AD 25 08 00 A0 01 00 00 00 00` (`lui $t5, ...; addiu $t5, $t5, ...; jr $t5; nop` jump stubs)

The exact MIPS core/SoC model (e.g., NEC VR-series or Toshiba TX-series) is not yet identified from the binary alone.

### 2. Firmware Flash Blocks & `MIUT` Module Architecture
- `fw+0x0000800`: `Program Block   KN2400000910000004/12/06` (`KN2600000910000004/12/06` in `KN26`), showing build date `04/12/06` (`2004-12-06`).
- `KN24_fw.bin` contains `5,016 / 10,725` non-fill sectors across `93` contiguous non-empty ranges (`4,976 / 10,725` in `KN26_fw.bin`).
- Modules are prefixed with a `MIUT` header (`29` hits in `KN24_fw.bin`) containing a module name, subsystem tag (`OS`, `OPT`, `DEV`, `FILE`, `FIL`), optional description (some Shift-JIS), and version string. Observed modules include:
  - Core / OS: `EVTIMER` (`Ver1.31`), `MEMORY` (`Ver2.30`), `LIBRARY` (`Ver1.30`), `SLIB` (`Ver2.22`), `HL` (`Ver1.56`), `FILE` (`Ver2.06`), `IO_PORT` (`Ver3.08`), `SD` (`Ver3.50`, `Platform`), `CC` (`Ver302`, `Platform`), `IO_ASIC` (`Ver1.10`), `GiOS` (`Ver2.14`), `SRDB` (`ver01c`), `GiEL` (`Ver0.09`), `TR_LIB` (`Ver1.00`), `EVTMNG` (`Ver0.06`).
  - Peripherals / Storage / Bus: `DEVICE` (`Ver1.09`), `CDFILE` (`Ver1.32`), `ATAPI` (`Ver41C1`), `RS232C` (`Ver5.04`), `COM1` (`Ver5.04`), `AVC422` (`Ver0.00`, `AVC_LAN<->RS422`).
- Embedded UI/resource databases observed: `OUTD20020727` / `GothicDt20020727`, `GraphicDB  V0166` (`2004-09-24 19:58` in `KN24` vs. `2004-10-21 09:47` in `KN26`), `MARK`, `PartsDB V100`, `desDB`, and multilingual UI strings (English, German, French, Spanish, Italian, Dutch, Swedish, Danish, Portuguese, Norwegian, Finnish).
- Six valid `zlib`-compressed streams were detected by `kwi-inspect scan` (starting at `fw+0x017776C`), while no standard `ELF`, `PE/COFF`, or `WinCE` headers were found.
- No commercial RTOS branding string (such as `VxWorks`, `WinCE`, `ITRON`, `NORTi`, or `Linux`) was found in `KN24_fw.bin`; the operating system appears to be a DENSO proprietary / custom embedded OS built around `MIUT` modules (to be confirmed via disassembly).

### 3. `KN24` vs. `KN26` Comparison (`kwi-inspect diff`)
- `img0` and `img1` are **byte-for-byte identical** (`0` differing bytes).
- `fw` differs in **`2,574,560` bytes** across `890` coalesced ranges:
  - Platform ID (`KN24` vs. `KN26`) and `Program Block` checksum/signature metadata (`fw+0x0000800`–`0x0001800`).
  - Code and resource offsets/builds, e.g., `2D3DDual MapSingle M...` vs. `Dual MapSingle M...` (`fw+0x03A0170`), and different `GraphicDB` / `PartsDB` build timestamps (`2004-09` vs. `2004-10`).

- Four redundant `Program Block` headers (`fw+0x0800..0x1400`) and `32` flash blocks (`fw+0x2000..0x14DA000`) validated with 32-bit big-endian word sums; see [Phase 1 graphics & validation](phase1-graphics-and-validation.md).
- `26` sector-aligned `MIUT` modules (`EVTIMER`, `MEMORY`, `FILE`, `CDFILE`, `ATAPI`, `IO_ASIC`, `GiOS`, `SRDB`, `RS232C`, `AVC422`, etc.) mapped to virtual addresses `0x30000000..0x3FE00000`; see [Phase 1 `MIUT` & memory map](phase1-memory-map-and-miut.md).

## Reproducible Inspection Commands

Run from `tools/kwi-inspect/`:

```powershell
go test -count=1 -v ./...
go run . info ..\..\data\extracted\LOADING.KWI
go run . diff ..\..\data\extracted\LOADING.KWI
go run . scan ..\..\data\extracted\LOADING.KWI
go run . extract ..\..\data\extracted\LOADING.KWI ..\..\data\extracted\kwi
go run . splash ..\..\data\extracted\LOADING.KWI ..\..\data\extracted\kwi
go run . miut ..\..\data\extracted\LOADING.KWI ..\..\data\extracted\kwi\KN24_ghidra_map.json
go run . progblock ..\..\data\extracted\LOADING.KWI
```
