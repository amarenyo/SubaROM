# SubaROM

**Reverse engineering and software development for the factory Subaru Legacy DVD navigation system.**

![Status](https://img.shields.io/badge/status-research-orange)
![Platform](https://img.shields.io/badge/platform-Subaru%20Legacy%20BL%2FBP-blue)
![Model year](https://img.shields.io/badge/model%20year-2006-lightgrey)

## Overview

SubaROM is an independent research project investigating the hardware, firmware and navigation data of the factory-installed DVD navigation system in the fourth-generation Subaru Legacy.

The project aims to document the original platform, develop tools for analysing its firmware and data formats, and investigate whether the system can be extended with custom software and updated navigation data.

Rather than replacing the navigation system with an aftermarket head unit, SubaROM focuses on preserving and reusing the original navigation computer, display and input devices wherever possible.

**Current status:** Preliminary research. Custom code execution, hardware emulation and modified navigation data have not yet been demonstrated on the target device.

## Target platform

| Property | Details |
| --- | --- |
| Manufacturer | Subaru |
| Vehicle | Legacy 3.0R sedan |
| Chassis | BL / BLE, pre-facelift |
| Model year | 2006 |
| Market | Europe / Switzerland |
| Navigation system | Factory DVD-based navigation |
| Original map edition | Presumed 2005; verification pending |
| Latest compatible map edition | Reportedly 2012, according to Subaru; exact release and part number pending verification |
| Navigation unit manufacturer and model | Unknown |
| Processor architecture | Unknown |
| RAM and storage | Unknown |
| Operating system | Unknown |
| Optical drive interface | Unknown |
| Firmware update and recovery mechanisms | Unknown |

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

- [ ] Record the navigation computer, display and DVD part numbers.
- [ ] Document installed firmware and map versions.
- [ ] Create a complete image of the original navigation DVD.
- [ ] Verify and record SHA-256 checksums of the disc image.
- [ ] Identify and obtain a legitimate copy of the latest compatible map edition.
- [ ] Collect relevant service manuals, technical service bulletins and hardware documentation.

### Phase 1: Hardware and firmware analysis

- [ ] Document the DVD filesystem, directory structure and file types.
- [ ] Distinguish executable firmware from maps, resources and other data.
- [ ] Determine whether KWI/KIWI formats are used and identify their variants.
- [ ] Identify processor architecture, executable formats and operating system.
- [ ] Compare available firmware revisions using binary diffing.
- [ ] Analyse the boot process, memory layout and update validation mechanisms.
- [ ] Identify hardware interfaces and recovery options.

### Phase 2: Development environment

- [ ] Implement read-only analysis and extraction utilities.
- [ ] Investigate compatibility with recordable and rewritable DVD media.
- [ ] Identify the optical drive communication protocol.
- [ ] Evaluate optical drive emulation and alternative development interfaces.
- [ ] Assess the feasibility of processor or system emulation on a host computer.
- [ ] Establish a reproducible cross-compilation and testing workflow.
- [ ] Validate an appropriate recovery procedure before testing modified software on hardware.

### Phase 3: Custom code execution

- [ ] Establish a minimal, reproducible custom code execution proof of concept.
- [ ] Display text or a test image on the original screen.
- [ ] Investigate touchscreen and physical input interfaces.
- [ ] Establish access to graphics, memory, timing and file I/O.
- [ ] Investigate audio output where supported.
- [ ] Document the available platform APIs and hardware constraints.

### Phase 4: Native DOOM port

- [ ] Select a suitable portable DOOM engine.
- [ ] Implement the required platform abstraction layer.
- [ ] Port framebuffer output, input handling, timing and file access.
- [ ] Run DOOM directly on the original navigation computer using legitimately obtained game data.
- [ ] Measure frame rate, memory consumption, load times and stability.
- [ ] Document and demonstrate the implementation while the vehicle is stationary.

### Phase 5: Navigation data and additional applications

- [ ] Document map geometry, indexing, search and routing data structures.
- [ ] Prepare an OpenStreetMap extract for a small test region.
- [ ] Evaluate a compatible map converter or an independent navigation application.
- [ ] Validate map rendering, address search and route calculation against known test cases.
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
