# SubaROM

**Reverse engineering and software development for the factory Subaru Legacy DVD navigation system.**

![Status](https://img.shields.io/badge/status-research-orange)
![Platform](https://img.shields.io/badge/platform-Subaru%20Legacy%20BL%2FBP-blue)
![Model year](https://img.shields.io/badge/model%20year-2006-lightgrey)

## Overview

SubaROM is an independent research project investigating the hardware, firmware and navigation data of the factory-installed DVD navigation system in the fourth-generation Subaru Legacy.

The project aims to document the original platform, develop tools for analysing its firmware and data formats, and investigate whether the system can be extended with custom software and updated navigation data.

Rather than replacing the navigation system with an aftermarket head unit, SubaROM focuses on preserving and reusing the original navigation computer, display and input devices wherever possible.

**Current status:** Phase 0 disc preservation & hardware identification (`FVZ201ELF2/ERF2`), Phase 1 static & on-device analysis (`© 2004 KENWOOD CORPORATION` `0910`, RAM-resident `LOADING.KWI`, KIWI map/routing/address/POI/RDS-TMC databases), Phase 2 host-side **OSM → KIWI converter, `ALLDATA.KWI` Level 0 patcher & 2005-vs-OSM comparator (`osm2kiwi`, `compare`, `extract`, `patch-alldata`)**, **Phase 3 live freestanding MIPSEL C execution on hardware (`kwi-inspect patch-test2`, Zig `0.17.1`, `kiwi-inspect build-test-dvdr`)**, and **Phase 4 native DOOM port (`kwi-inspect patch-doom`, `doomgeneric` + embedded Shareware `DOOM1.WAD` v1.9)** are implemented and verified. On-device boot of **DOOM v2** executed live on hardware (title screen `FPS:28`, full attract demo at 14–16 FPS, zero watchdog reset, revealing active VRAM buffer `0xA30F8000` and continuous `U2` UART traffic). **DOOM v3** (`subarom-doom-dvdr.iso`, `3,341,895,680` B) adds read-only active VRAM discovery, fast partial-viewport flushing (`64 KB`), a native `CORE1` 12-bit `DOUT0` Ping-Pong DMA sound driver (`subarom_i_sound.c`, 8-channel `11,025 Hz` SFX), and multi-channel UART sniffing — verified offline and ready for vehicle testing; see [Phase 3/4 custom code, hardware & DOOM port](docs/phase3-custom-code-and-hardware.md), [Phase 0 disc preservation](docs/phase0-disc-preservation.md), [Phase 1 `LOADING.KWI` analysis](docs/phase1-loading-kwi.md), [Phase 1 hardware observations](docs/phase1-hardware-observations.md), [Phase 1 `MIUT` & memory map](docs/phase1-memory-map-and-miut.md), [Phase 1 graphics & validation](docs/phase1-graphics-and-validation.md), [Phase 1 DVD validation checks](docs/phase1-dvd-validation.md), [Phase 1 KIWI map data](docs/phase1-kiwi-map-data.md), [Phase 1 KIWI routing graph](docs/phase1-kiwi-routing.md), [Phase 1 KIWI address index](docs/phase1-kiwi-address-index.md), [Phase 2 OSM → KIWI converter](docs/phase2-osm-to-kiwi.md), [tools/kwi-inspect](tools/kwi-inspect/), and [tools/kiwi-inspect](tools/kiwi-inspect/). The owner also [confirmed a successful DVD+R DL read](docs/phase1-optical-cd.md#vehicle-test-record) using the unchanged original ISO. Modified maps remain untested on the unit.

See [DVD mastering and regional integration](docs/phase2-dvd-mastering.md) for the verified DVD tree, optional UDF image, regional audit and POI name search.

See [optical drive analysis and CD probe](docs/phase1-optical-cd.md) for the ISO 9660 check and the limits of the recognition test.

The [disc rejection trace](docs/phase1-disc-trace.md) links German messages to firmware resources and tests the event handler, UI selector and ATAPI branches on KN24 and KN26.

## Verified Findings Summary

| Area | Verified Result | Reference |
| --- | --- | --- |
| Original Media & `LOADING.KWI` | `8,378,548,224` B UDF 1.02 image (`464210-4771`); 32-bit MIPSEL firmware with `MIUT` modules (`ATAPI`/`CDFILE`), `400×240` RLE splash screens (`GraphicDB`), and `sum32BE` checksums in `LOADING.KWI` `Program Block` | [phase0-disc-preservation.md](docs/phase0-disc-preservation.md), [phase1-loading-kwi.md](docs/phase1-loading-kwi.md), [phase1-memory-map-and-miut.md](docs/phase1-memory-map-and-miut.md), [phase1-graphics-and-validation.md](docs/phase1-graphics-and-validation.md) |
| On-Device Hardware, UI, POI & TMC | Verified `© 2004 KENWOOD CORPORATION` rev. `0910` (`2004 ver.1`); `LOADING.KWI` runs from battery-backed volatile RAM (reloads from DVD only after battery disconnect; OS keeps running & hot-swaps DVDs); `FAHRZEUGSIGNAL` inputs (`RÜCK`, `PKL.`, `BEL.`, `GSW.`, `GPS`); `IDX/POISR107.IDX` (`42.58 MB`) + `TELSR107.IDX` (`966 KB`) & `KN24_fw.bin` `RDS-TMC` (`72` hits) | [phase1-hardware-observations.md](docs/phase1-hardware-observations.md) |
| DVD Validation (`KN24_fw.bin`) | No full-file checksum/signature over `ALLDATA.KWI`; firmware checks Sector 0 (`2,048` B) header metadata, `VERSION.TXT`, root `.KWI` file presence, and `AFEU:` spec prefix | [phase1-dvd-validation.md](docs/phase1-dvd-validation.md) |
| Map Geometry (`ALLDATA.KWI`) | PDMF parcels on `1/48° × 1/32°` Level 0 mesh (`X,Y ∈ [0..4096]`): Frame 0 (`RDF` + `Meta14` `GlobalLinkID`), Frame 1 (`BDF`), Frame 2 (`NDF`); bit-exact round-trip encoder, intra-sector Level 0 dir discovery (`0x0E22+0x5A4`), and `4×4` alpine super-parcel splitting (`0xA033` → `0xE000`) | [phase1-kiwi-map-data.md](docs/phase1-kiwi-map-data.md), [phase2-osm-to-kiwi.md](docs/phase2-osm-to-kiwi.md) |
| Routing Graph (`STDKIR.KWI`) | RPMF blocks (`15,048` entries, 4 levels) with `SF0` nodes, `SF1` edges + `ProhibTurns`, `SF2` `AllDataLinkID` / `RoadClass` speed weighting (`0x0C00`–`0x0800`) / `DirFlags` one-ways / `LengthMeters`, `SF7` 24-bit tile coords; bit-exact round-trip + cross-block Dijkstra routing | [phase1-kiwi-routing.md](docs/phase1-kiwi-routing.md) |
| Address Index (`IDX/SADSR107.IDX`) | Dynamic `DFSR` pointer tree (`CITY P4` `8,004` records → `SC P2/P4` `2,439` streets in Zürich → `ADDRESS RANGE P4` house numbers, `ZIPN`, and `32`-bit `LinkID`); bit-exact round-trip + offline geocoder + end-to-end address navigation | [phase1-kiwi-address-index.md](docs/phase1-kiwi-address-index.md) |
| Live OSM → KIWI (`osm2kiwi`, `compare`, `patch-alldata`) | Pure-Go `.osm`/`.osm.gz`/`.osm.pbf` compiler (`ALLDATA` + `STDKIR` + `SADSR`) + safe `extract`/`patch-alldata` (`2.74 GB` copy verified); live Zürich HB extract (`95,850` nodes, `16,168` ways) compiled to `120,224` B `L0_2274_273.bin` with `250` common streets (`98.0%` OSM / `79.4%` 2005 overlap) | [phase2-osm-to-kiwi.md](docs/phase2-osm-to-kiwi.md) |
| Custom `LOADING.KWI` Boot & Live C Execution | Test 1 (`patch-test1`) booted custom text; **Test 2 (`patch-test2`, Zig `0.17.1` MIPSEL C in `b=03` `KSEG0 0x80400000`)** ran live on hardware (`VERSION` & `PARTS INFORMATION` = `DOOM`), rendered 450 frames to `0xA3100000` (proving **8-bit indexed CLUT scanout**, `416` B/line, ~45 FPS), and reloaded fresh from DVD via PIN `999999` + ignition cycle without battery pull. Service diag PIN `014220` & `IC106` `PIOE14` `300 ms` watchdog verified | [phase3-custom-code-and-hardware.md](docs/phase3-custom-code-and-hardware.md) |
| Native DOOM Port (`patch-doom`, v2 Hardware / v3 Ready) | **v2 verified live on hardware** (title `FPS:28`, attract demo 14–16 FPS, zero watchdog reset). **v3** (`478,832` B soft-float MIPSEL, `0` FPU/`syscall`/`break`/`PIOC`) adds read-only active VRAM discovery (`0xA30F8000` wrap fix), `64 KB` partial-viewport flush, `CORE1` 12-bit `DOUT0` Ping-Pong DMA 8-ch SFX (`11,025 Hz`), and multi-channel UART sniffer; host PCM (`starts=43`, `269,289` nonzero), PNGs, `64/64` `sum32BE`, `KN24`/`KN26` `SWAD`, and ISO `LBA 1018` SHA-256 verified | [phase3-custom-code-and-hardware.md](docs/phase3-custom-code-and-hardware.md) |

## Target platform

| Property | Details |
| --- | --- |
| Manufacturer | Subaru |
| Vehicle | Legacy 3.0R sedan |
| Chassis | BL / BLE, pre-facelift |
| Model year | 2006 |
| Market | Europe / Switzerland |
| Navigation system | Factory DVD-based navigation |
| Original map edition | `2004 ver.1` (Volume ID `464210-4771`, mastered `2004-12-15`, KIWI `AFEU/AGEU 2.47`) |
| Latest compatible map edition | Reportedly 2012, according to Subaru; exact release and part number pending verification |
| Navigation unit manufacturer and model | **`Kenwood FVZ201ELF2 / FVZ201ERF2`** (Subaru `86271AG010` LHD / `86271AG030` RHD, Navi board `W02-3398-15`, `© 2004 KENWOOD CORPORATION` rev. `0910`; `LOADING.KWI` targets `KN24` and `KN26`) |
| Processor architecture | `32-bit little-endian MIPS (MIPSEL)` (`IC701` `CORE1` SoC, `12.080964 MHz` `X701`, MIPS2 kernel mode `CP0.Status.KSU == 0`) |
| RAM and storage | **`64 MB` SDRAM** (`4 × HY57V281620HCI`, 64-bit bus, battery-backed self-refresh via `IC106` `SDCKE`), **`512 KB` battery-backed SRAM** (`M5M5V416BTP70H` + `BAT101`), **`2 MB` NOR Flash Boot-ROM** (`MBM29LV160BE-90`) |
| Operating system | Custom DENSO `MIUT`-module embedded OS (runs continuously in RAM even with DVD ejected; `IC106` `MB89935B` monitors `PIOE14` `300 ms` watchdog) |
| Optical drive interface | `DVS-3030` (`X92-4750-00`), `ATAPI` (`MIUT` modules `ATAPI`/`CDFILE`, taskfile table at `0xAB000000`) |
| Display (observed on unit & splash screens) | `400 × 240`, **`8`-bit indexed CLUT** (`416` B/line scanout at `0xA3100000`, `CXA2106R` RGB encoder, `DISP-TX/RX` serial buttons/touch) |
| Firmware update and recovery mechanisms | Boot ROM reloads `LOADING.KWI` from DVD after battery disconnect or `0x80016800` clear + ignition cycle (PIN `999999` verified on Test 2), plus front pinhole `RESET` switch (`S2`) |

Compatibility with other Legacy and Outback models is not assumed. Regional hardware and firmware differences will be documented where identified.

## Project objectives

- **Hardware documentation:** Identify the processor, memory, storage, peripheral interfaces and optical drive architecture.
- **Firmware analysis:** Investigate executable formats, boot stages, update mechanisms, integrity checks and firmware revisions.
- **Custom software execution:** Establish a reproducible method for running independently developed software on the original navigation computer.
- **Development tooling:** Build utilities for inspecting, extracting, comparing and validating firmware and navigation data.
- **Optical drive emulation:** Investigate a virtual DVD drive or another development interface to reduce reliance on physical media.
- **Updated navigation:** Evaluate whether current OpenStreetMap data can be converted into a compatible format or used by an alternative navigation application.
- **Application porting:** Use a native DOOM port as a proof of concept for graphics, input, timing, memory management and file access.

## Roadmap

### Phase 0: Identification and preservation

- [x] Record the navigation computer, display and DVD part numbers *(`FVZ201ELF2`/`ERF2`, `86271AG010`/`030`, board `W02-3398-15`, drive `DVS-3030` `X92-4750-00`)*.
- [x] Document installed firmware and map versions *(revision `0910`, `© 2004 KENWOOD CORPORATION`, map `2004 ver.1`)*.
- [x] Create a complete image of the original navigation DVD.
- [x] Verify and record SHA-256 checksums of the disc image.
- [ ] Identify and obtain a legitimate copy of the latest compatible map edition.
- [x] Collect relevant service manuals, technical service bulletins and hardware documentation *(Kenwood `B53-0081-00` referenced locally; not committed)*.

### Phase 1: Hardware and firmware analysis

- [x] Document the DVD filesystem, directory structure and file types.
- [x] Distinguish executable firmware from maps, resources and other data.
- [x] Determine whether KWI/KIWI formats are used and identify their variants.
- [ ] Identify processor architecture, executable formats and operating system *(32-bit MIPSEL, KWI containers, and DENSO `MIUT` OS modules verified; exact SoC part number & boot ROM pending)*.
- [ ] Compare available firmware revisions using binary diffing.
- [ ] Analyse the boot process, memory layout and update validation mechanisms.
- [ ] Identify hardware interfaces and recovery options.

### Phase 2: Development environment

- [x] Implement read-only analysis and extraction utilities.
- [x] Investigate compatibility with recordable and rewritable DVD media *(DVD+R DL unchanged ISO read & 4.7 GB single-layer DVD-R patched `LOADING.KWI` cold boot verified on unit; CD-R rejected; DVD+RW untested)*.
- [ ] Identify the optical drive communication protocol.
- [ ] Evaluate optical drive emulation and alternative development interfaces.
- [ ] Assess the feasibility of processor or system emulation on a host computer.
- [x] Establish a reproducible cross-compilation and testing workflow *(Zig `0.17.1` freestanding 32-bit MIPSEL C → `kwi-inspect patch-test2` → `kiwi-inspect build-test-dvdr`)*.
- [x] Validate an appropriate recovery procedure before testing modified software on hardware *(battery disconnect & PIN `999999` + ignition cycle reload from DVD verified on Test 2)*.

### Phase 3: Custom code execution

- [x] Establish a minimal, reproducible custom code execution proof of concept *(Test 2 Zig-compiled C payload in `b=03` `KSEG0 0x80400000` displayed `DOOM` on `VERSION`/`PARTS INFORMATION` and ran a 450-frame VRAM playground via PIN `666666`)*.
- [x] Display text or a test image on the original screen *(`© 2004 SUBAROM TEST 2 DOOM`, `DOOM` version string, and live C-rendered 8-bit CLUT framebuffer on `0xA3100000`)*.
- [ ] Investigate touchscreen and physical input interfaces.
- [ ] Establish access to graphics, memory, timing and file I/O.
- [ ] Investigate audio output where supported.
- [ ] Document the available platform APIs and hardware constraints.

### Phase 4: Native DOOM port

- [x] Select a suitable portable DOOM engine *(`doomgeneric`, `CMAP256` 8-bit indexed mode)*.
- [x] Implement the required platform abstraction layer *(`tools/kwi-inspect/payloads/doom/`)*.
- [x] Port framebuffer output, input handling, timing and file access *(8-bit CLUT scanout, 12-bank `IO_ASIC` UART + `SwM` polling + multi-channel hex sniffer, wrap-safe CP0 `Count`, RFC 1951 multi-chunk inflate + in-memory VFS, `CORE1` 12-bit `DOUT0` Ping-Pong DMA 8-ch SFX)*.
- [x] Run DOOM directly on the original navigation computer using legitimately obtained game data *(**v2 verified live on hardware**: title screen `FPS:28`, attract demo 14–16 FPS, zero watchdog reset; **v3** `subarom-doom-dvdr.iso` ready for wrap-fix + `DOUT0` audio + `TAB2` UART test)*.
- [ ] Measure frame rate, memory consumption, load times and stability.
- [ ] Document and demonstrate the implementation while the vehicle is stationary.

### Phase 5: Navigation data and additional applications

- [x] Document map geometry, indexing, search and routing data structures.
- [x] Prepare an OpenStreetMap extract for a small test region.
- [x] Evaluate a compatible map converter or an independent navigation application.
- [x] Validate map rendering, address search and route calculation against known test cases.
- [ ] Assess the feasibility of additional applications, NES emulation and an embedded Linux port.
- [ ] Evaluate integration with [OpenStageRGB](https://github.com/amarenyo/OpenStageRGB).

## Proposed development workflow

```mermaid
flowchart LR
    A[Original DVD] --> B[Verified disc image]
    B --> C[Static analysis]
    C --> D[Platform documentation]
    D --> E[Development tools]
    E --> F[Custom software]
    F --> G[Emulation or test environment]
    G --> H[Original hardware]
```

This workflow represents the intended development process rather than an existing implementation. The availability of an emulator and the ability to execute custom software depend on the results of the initial hardware and firmware investigation. Hardware testing is conditional on establishing an appropriate recovery procedure.

## Tools and research references

| Tool or resource | Intended use |
| --- | --- |
| [Ghidra](https://github.com/NationalSecurityAgency/ghidra) | Disassembly and decompilation |
| [Binwalk](https://github.com/ReFirmLabs/binwalk) | Embedded data and firmware analysis |
| [ImHex](https://github.com/WerWolv/ImHex) | Binary inspection and format analysis |
| [Diaphora](https://github.com/joxeankoret/diaphora) | Binary and function comparison |
| [QEMU](https://www.qemu.org/) | Potential processor and system emulation |
| [kiwiread](https://github.com/jharg/kiwiread) | Reference implementation for KIWI navigation data |
| [kwi](https://github.com/KarpelesLab/kwi) | Reference for KWI firmware containers |
| [doomgeneric](https://github.com/ozkl/doomgeneric) | Candidate engine for a native DOOM port |
| [OpenStreetMap](https://www.openstreetmap.org/) | Open geographic data |
| [Geofabrik](https://download.geofabrik.de/) | Regional OpenStreetMap extracts |
| [ZuluIDE](https://github.com/ZuluIDE) | Reference for optical drive emulation |

These resources are starting points for research. Compatibility with the target navigation system has not been established.

AI-assisted development and reverse-engineering tools may be used to support the investigation. Technical findings and generated code must be independently reviewed and validated through reproducible tests.

## Planned repository structure

```text
SubaROM/
├── README.md
├── docs/               # Hardware, firmware and format documentation
├── tools/              # Analysis utilities and data converters
├── firmware/           # Original project code and build configuration
├── emulator/           # Experimental emulation components
├── ports/
│   └── doom/           # Experimental native DOOM port
├── navigation/         # Navigation data and software tooling
├── tests/              # Test cases and reproducible validation
└── .gitignore
```

The directory layout is provisional and may change as the platform becomes better understood. Proprietary firmware, commercial map data and original disc images are not intended for inclusion in the public repository.

## Research principles and safety

- Initial analysis is performed offline and read-only using copies of original media.
- Original data is preserved, and all research findings should be traceable to a specific hardware or firmware revision.
- Modified firmware is not tested on the navigation computer until relevant risks and recovery options have been assessed. Disconnecting the vehicle battery is not considered a verified recovery mechanism.
- The project is limited to the navigation and infotainment system. Engine management, braking, airbags and other safety-critical vehicle systems are outside its scope.
- Experimental software and interactive demonstrations must only be used while the vehicle is stationary. Experimental navigation data is not suitable for reliance during road use without appropriate validation.
- Copyrighted firmware, commercial map data and game assets must not be redistributed without permission. Third-party software and geographic data remain subject to their respective licences, including OpenStreetMap's ODbL and attribution requirements.

## Contributing

Technical documentation, hardware identification, firmware research and relevant reverse-engineering experience are welcome.

When reporting a finding, include the device model, part number, region, firmware or map version, and reproducible evidence where available. Clearly distinguish verified observations from hypotheses.

The current research priorities are identifying the European pre-facelift BL/BP navigation computer, locating documentation for its internal hardware and identifying the final compatible navigation DVD.

## Licence

The original source code of SubaROM is licensed under the GNU Affero
General Public License v3.0 (AGPL-3.0-only).

You are free to use, modify, and redistribute this software, including
for commercial purposes, provided that you comply with the licence terms.
Distributed derivative works must remain under the same licence, and
modified versions made available through a network must offer their
corresponding source code to interacting users.

Third-party components retain their respective licences.

Proprietary firmware, original navigation software, and copyrighted
map data are not covered by this licence.

See the [LICENSE](LICENSE) file for the full licence text.

## Disclaimer

SubaROM is an independent research project. It is not affiliated with, endorsed by or supported by Subaru or the manufacturers of the original navigation hardware. All trademarks belong to their respective owners.
