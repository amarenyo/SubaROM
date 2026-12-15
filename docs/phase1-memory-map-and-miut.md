# Phase 1: `MIUT` Module Format, Memory Map & Peripheral MMIO

This document specifies the `MIUT` module headers, virtual memory layout, and observed `kseg1` hardware register references inside `KN24_fw.bin` and `KN26_fw.bin`.

## `MIUT` Binary Header Format (`0x60` Bytes)

All `26` real `MIUT` modules sit on `2048`-byte sector boundaries and share the following header structure (strings are NUL-padded; integer pointers are 32-bit little-endian):

| Offset | Size | Type | Field | Example (`EVTIMER`) |
| --- | ---: | --- | --- | --- |
| `+0x00` | 8 | `char[8]` | Magic | `"MIUT\0\0\0\0"` |
| `+0x08` | 12 | `char[12]` | Module name | `"EVTIMER"` |
| `+0x14` | 4 | `char[4]` | Subsystem tag | `"OS"`, `"OPT"`, `"DEV"`, `"FILE"`, `"FIL"` |
| `+0x18` | 32 | `char[32]` | Description (ASCII or Shift-JIS) | `"EVTIMER"` |
| `+0x38` | 8 | `char[8]` | Version string | `"Ver1.31"` |
| `+0x40` | 16 | `char[16]` | Build date string | `"97/04/09"` |
| `+0x50` | 4 | `uint32 LE` | Virtual load base address | `0x30000000` |
| `+0x54` | 4 | `uint32 LE` | Virtual entry point | `0x30000078` |
| `+0x58` | 4 | `uint32 LE` | Reserved / secondary field | `0x00000000` |
| `+0x5C` | 4 | `uint32 LE` | Initial / vector table field | `0x30000450` |

## `KN24` Module Table (`26` Modules)

Extracted via `go run . miut ..\..\data\extracted\LOADING.KWI ..\..\data\extracted\kwi\KN24_ghidra_map.json` (in `KN26`, `FwOff` values from `DEVICE` onward are identical until `TR_LIB`/`COM1`/`AVC422`, and `SD` entry point is `0x30E00E00`):

| Idx | Name | Subsys | Version | Build Date | `fw` Offset | Est. Size | Virtual Base | Entry Point | Observed `lui` `0xA000..0xBFFF` Immediates |
| ---: | --- | --- | --- | --- | --- | ---: | --- | --- | --- |
| 0 | `EVTIMER` | `OS` | `Ver1.31` | `97/04/09` | `0x0002000` | `0x000800` | `0x30000000` | `0x30000078` | `-` |
| 1 | `MEMORY` | `OS` | `Ver2.30` | `99/02/01` | `0x0003000` | `0x005000` | `0x30200000` | `0x30202750` | `-` |
| 2 | `LIBRARY` | `OS` | `Ver1.30` | `97/04/09` | `0x0009000` | `0x001800` | `0x30300000` | `0x30300354` | `-` |
| 3 | `SLIB` | `OS` | `Ver2.22` | `03/06/06` | `0x000B000` | `0x036000` | `0x30400000` | `0x30415164` | `0xA5000000`, `0xA5A50000`, `0xAC040000`, `0xAF000000` |
| 4 | `HL` | `OS` | `Ver1.56` | `98/10/23` | `0x0045000` | `0x00B000` | `0x30500000` | `0x30506204` | `0xAA000000`, `0xAC080000` |
| 5 | `FILE` | `OS` | `Ver2.06` | `2001/04/17` | `0x0051000` | `0x005000` | `0x30600000` | `0x306000F0` | `-` |
| 6 | `IO_PORT` | `OS` | `Ver3.08` | `2001/04/11` | `0x0057000` | `0x001000` | `0x30700000` | `0x307000C8` | `0xB0000000` |
| 7 | `PF` | `OS` | `Ver2.14` | `2001/04/25` | `0x0058000` | `0x006000` | `0x30800000` | `0x30800100` | `-` |
| 8 | `ACC` | `DEV` | `Ver0.30` | `2002/09/06` | `0x005F000` | `0x001000` | `0x30A00000` | `0x30A00068` | `-` |
| 9 | `VS` | `OPT` | `Ver1.87` | `2001/08/20` | `0x0072000` | `0x001800` | `0x30D00000` | `0x30D00100` | `0xA00F0000` |
| 10 | `SD` | `OS` | `Ver3.50` | `98/12/22` | `0x0074000` | `0x00B000` | `0x30E00000` | `0x30E00EA8` | `-` |
| 11 | `CC` | `OS` | `Ver302` | `99/01/14` | `0x0080000` | `0x004000` | `0x30F00000` | `0x30F00588` | `-` |
| 12 | `IO_ASIC` | `OS` | `Ver1.10` | `01/08/31` | `0x0087000` | `0x03C800` | `0x31000000` | `0x31000460` | `0xA0000000`, `0xA00F0000`, `0xAC000000`, `0xAF000000`, `0xAF040000`, `0xAF080000`, `0xB4000000` |
| 13 | `DEVICE` | `DEV` | `Ver1.09` | `2002/07/29` | `0x0154000` | `0x000800` | `0x37000000` | `0x37000070` | `-` |
| 14 | `CDFILE` | `FILE` | `Ver1.32` | `2002/09/25` | `0x0155000` | `0x004000` | `0x37100000` | `0x371000E8` | `-` |
| 15 | `ATAPI` | `OS` | `Ver41C1` | `02/09/02` | `0x015A000` | `0x004800` | `0x37200000` | `0x37200158` | `-` (see MMIO table below) |
| 16 | `GiOS` | `OS` | `Ver2.14` | `98/10/14` | `0x0160000` | `0x03C800` | `0x37300000` | `0x373058A0` | `0xA3000000`, `0xA3100000`, `0xAF000000`, `0xAF0F0000`, `0xB0000000`, `0xB1000000`, `0xB2000000`, `0xB3000000`, `0xBFFF0000` |
| 17 | `SRDB` | `OS` | `ver01c` | `01/10/26` | `0x01E1000` | `0x008000` | `0x37900000` | `0x37900204` | `-` |
| 18 | `GiEL` | `OS` | `Ver0.09` | `98/10/20` | `0x01F2000` | `0x007800` | `0x37A00000` | `0x37A003AC` | `-` |
| 19 | `RS232C` | `FIL` | `Ver5.04` | `2002/10/16` | `0x01FA000` | `0x003000` | `0x37D00000` | `0x37D001FC` | `-` |
| 20 | `OBJFCT` | `OPT` | `Ver0.50` | `99/10/31` | `0x01FD000` | `0x001000` | `0x38000000` | `0x38000144` | `-` |
| 21 | `EVTMNG` | `OPT` | `Ver0.06` | `99/10/31` | `0x0204000` | `0x004000` | `0x38300000` | `0x38300638` | `0xB8000000` |
| 22 | `SwM` | `OS` | `Ver0.00` | `99/10/17` | `0x0208000` | `0x005000` | `0x38500000` | `0x38500840` | `-` |
| 23 | `TR_LIB` | `OS` | `Ver1.00` | `98/08/26` | `0x056E000` | `0x010800` | `0x3D000000` | `0x3D000C40` | `-` |
| 24 | `COM1` | `FIL` | `Ver5.04` | `2002/10/16` | `0x06E6000` | `0x003000` | `0x3E500000` | `0x3E5001FC` | `-` |
| 25 | `AVC422` | `OPT` | `Ver0.00` | `01/08/31` | `0x0722000` | `0x002800` | `0x3FE00000` | `0x3FE000E8` | `-` |

> **Note on `lui` scan:** Some `0xA000..0xBFFF` upper immediates (such as `0xA5A50000` or `0xBFFF0000`) may be magic constants or masks rather than peripheral MMIO bases; each address needs verification in disassembly.

## Observed `ATAPI` Hardware Table (`fw+0x15A078`)

Inside the `ATAPI` module (`Ver41C1`, `02/09/02`), a pointer table in the module header (`+0x78..+0x97`) references little-endian `kseg1` addresses on 2-byte taskfile register spacing:

- Taskfile-style register pointers: `0xAB000000`, `0xAB000002`, `0xAB000004`, `0xAB000008`, `0xAB00000A`, `0xAB00000C`, `0xAB00000E`
- Auxiliary / control register pointer: `0xAB800000`
- Recognized drive vendor/model strings (`fw+0x15A108..`): `KENWOOD `, `FJ-TEN  `, `MATSHITA`, `DVS-1000`, `DVS-2000`

## Importing `KN24_fw.bin` into Ghidra

1. Extract `KN24_fw.bin` and generate `KN24_ghidra_map.json` locally under `data/extracted/kwi/`:
   ```powershell
   cd tools\kwi-inspect
   go run . extract ..\..\data\extracted\LOADING.KWI ..\..\data\extracted\kwi
   go run . miut ..\..\data\extracted\LOADING.KWI ..\..\data\extracted\kwi\KN24_ghidra_map.json
   ```
2. Open `data/extracted/kwi/KN24_fw.bin` in Ghidra with processor language **`MIPS:LE:32:default`**.
3. Map each module in `KN24_ghidra_map.json` from its `fw_offset` (`est_size` bytes) to `virt_base` (e.g., `0x30000000` for `EVTIMER`, `0x37200000` for `ATAPI`, `0x37300000` for `GiOS`) and disassemble starting at `entry_addr`.
