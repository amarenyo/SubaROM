# Phase 1: On-Device Hardware, Boot & Subsystem Observations

This document records verified runtime behavior observed directly on the factory navigation unit inside a 2006 Subaru Legacy 3.0R (pre-facelift BL/BLE, Europe/Switzerland), together with corresponding static findings in `LOADING.KWI` (`KN24_fw.bin`) and `IDX/`.

> All screen photographs in [images/](images/) were re-encoded without EXIF/GPS metadata; location-bearing diagnostic and map screens were excluded.

## 1. Manufacturer, Firmware Revision & Map Edition (`VERSION` Screen)

![On-device VERSION screen showing 0910, © 2004 KENWOOD CORPORATION, and 2004 ver.1](images/hw-version-screen.jpg)

Direct readout from the unit's `VERSION` diagnostics screen confirms:
- **System / software vendor:** `© 2004 KENWOOD CORPORATION` — resolving why the platform IDs in `LOADING.KWI` (`KN24`, `KN26`) and ATAPI strings in `KN24_fw.bin` carry `KENWOOD` / `KN` branding while reading DENSO's KIWI (`AFEU/AGEU 2.47`) map databases.
- **Installed firmware revision:** `0910` (matching the `Program Block` header `"KN2400000910000004/12/06"` inside `LOADING.KWI`).
- **Installed map edition:** `2004 ver.1` (matching `VERSION.TXT` and `ALLDATA.KWI`).

## 2. RAM-Resident `LOADING.KWI` & Battery-Disconnect Reload Behavior

![On-device NOW LOADING screen with green progress bar after battery disconnect](images/hw-loading-screen.jpg)

Disconnecting and reconnecting the vehicle battery triggers a **single** software load from DVD (`NOW LOADING — Software Loading, Don't turn off Power.` with a green progress bar across the top); subsequent normal ignition cycles boot directly into the UI without showing this screen again.

Technical conclusions:
1. **Volatile battery-backed RAM execution:** The `21,856,256`-byte `LOADING.KWI` firmware payload (`32` blocks mapped from `0x00150000`) is loaded by an internal boot ROM from DVD into RAM and retained via permanent `+B` standby power while the battery remains connected.
2. **Confirmed `GraphicDB` color palette:** On the live display, the loading background renders in the same blue theme decoded from `img0`/`img1` by [tools/kwi-inspect/splash.go](../tools/kwi-inspect/splash.go) (confirming the RGB channel order in [Phase 1 graphics & validation](phase1-graphics-and-validation.md) was already accurate; the unit's normal menus use a user-selectable red/orange theme in the photos below).
3. **Practical non-destructive recovery property:** Because `LOADING.KWI` is re-fetched cleanly from DVD after losing standby power, modified test builds that stay strictly RAM-resident (without writing internal non-volatile flash/EEPROM) can be recovered by disconnecting the battery, inserting the original DVD, and reconnecting power.

## 3. Running Without Disc & Hot-Swapping Map DVDs

![On-device warning screen without a map DVD inserted: ACHTUNG Bitte eine Karten-DVD einlegen.](images/hw-no-dvd-warning.jpg)

Removing the navigation DVD while the vehicle is powered on leaves the operating system, menus, and diagnostics responsive in RAM and displays `ACHTUNG — Bitte eine Karten-DVD einlegen.` until a valid KIWI map disc is inserted. Because no power cycle or firmware reload occurs during disc swaps, custom map discs using the original `LOADING.KWI` and metadata can be swapped directly in the running unit.

## 4. Touchscreen Menu Structure & DVD Index Mapping

| On-device `NAV.MENÜ` | On-device `ETAPPENZIEL EINTRAG` |
| :---: | :---: |
| ![NAV.MENÜ screen with Zieleingabe, Adressenspeicher, Sprache wählen, Navigationseinstellungen, Routenoptionen](images/hw-nav-menu.jpg) | ![ETAPPENZIEL EINTRAG screen with Adresse, Sonderziele (SoZ), Zielsuche über Karte, PLZ, Adressbuch, Voriges Ziel](images/hw-destination-menu.jpg) |

Each UI destination method maps directly to verified files on the DVD:
- **`Adresse`:** `IDX/SADSR1xx.IDX` (`SADSR107.IDX`, `35,323,236` B for Switzerland) — decoded in [Phase 1 KIWI address index](phase1-kiwi-address-index.md).
- **`Sonderziele (SoZ)`:** `IDX/POISR1xx.IDX` (`POISR107.IDX`, `42,575,910` B `DFSR` `POINT OF INTEREST` index containing gas stations, shops, restaurants, hotels, hospitals, parking garages, etc.), `IDX/POIDT001..049.IDX`, `IDX/TELSR1xx.IDX` (`TELSR107.IDX`, `966,004` B `TELEPHONE NUMBER`), `IDX/ARGSR*.IDX` (`Q-POI`), `IDX/EMGSR*.IDX`, and `PCT2DAT.KWI` (`2,314,448` B icons).
- **`PLZ`:** `IDX/PSTSR1xx.IDX` (`PSTSR107.IDX`, `33,012` B postal-code index).
- **`Zielsuche über Karte`:** `ALLDATA.KWI` (`2,744,621,057` B PDMF geometry/labels).
- **UI Themes:** The unit supports selectable UI palettes (blue factory default vs. user-selected red/amber seen in the menu screenshots above).

## 5. Vehicle Signal Diagnostics (`FAHRZEUGSIGNAL`)

The hardware diagnostics menu exposes real-time vehicle interface lines monitored by the navigation computer (text summary only; coordinates omitted):
- `RÜCK`: Reverse gear signal
- `PKL.`: Parking brake / handbrake interlock
- `BEL.`: Illumination / dimmer signal
- `GSW.`: Vehicle speed pulse (`km/h`)
- `GPS`: Satellite fix count and WGS84 DMS latitude/longitude readout

## 6. Traffic Subsystem (`RDS-TMC` / `VICS`) Observed in `KN24_fw.bin`

Static string inspection of `KN24_fw.bin` confirms built-in dynamic traffic rerouting:
- **RDS-TMC stack (`72` hits for `TMC`):** Strings include `"RDS-TMC-Informationen aktualisiert."`, `"TMC-Station"`, `"All Traffic Events"`, `"Reroute to avoid traffic congestion?"`, and `"Detour Entire Route"`.
- **Seasonal restrictions:** `"seasonal traffic restriction roads."` alongside `"Warning, there are traffic restriction roads"`.
- **Legacy shared DENSO code:** `3` hits for Japanese `VICS_3` / `VICSIN`.
- **Region & Area Code dictionary:** `IDX/FMCDT001.IDX` (`9,820,968` B, `DFM2` / `AREA CODE DICTIONARY`), with no standalone `TMC*.KWI` file at the disc root (indicating TMC location cross-references reside inside auxiliary subframes/frames of the KIWI database).
