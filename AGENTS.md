# AGENTS.md — SubaROM Agent Working Guidelines

This file defines the engineering, safety, verification, and documentation standards for AI coding agents working in **SubaROM**.

---

## 1. Project Context & Current Architecture

SubaROM is an independent reverse-engineering and tooling project for the 2006 Subaru Legacy 3.0R (pre-facelift BL/BLE, Europe/Switzerland) factory DVD navigation unit (`© 2004 KENWOOD CORPORATION`, firmware rev. `0910`, `32-bit MIPSEL`, reading DENSO KIWI `AFEU/AGEU 2.47` databases).

- **Documentation:** [README.md](README.md) and `docs/` (`phase0-*`, `phase1-*`, `phase2-*`).
- **Firmware & Splash Tooling:** `tools/kwi-inspect/` (Go stdlib only — `LOADING.KWI` inspection, `Program Block` `sum32BE` validation, `GraphicDB` RLE splash decoding, `MIUT` module mapping).
- **Map, Routing, Address & OSM Tooling:** `tools/kiwi-inspect/` (Go stdlib only — UDF 1.02 zero-copy reader, `ALLDATA.KWI` PDMF Frame 0/1/2 parser & bit-exact encoder, `STDKIR.KWI` RPMF routing parser/encoder & Dijkstra router, `IDX/SADSR107.IDX` `DFSR` geocoder & encoder, `osm2kiwi` XML/PBF compiler, `compare`, `extract`, `patch-alldata`).
- **Local Research Data (`data/`, strictly gitignored):** Original disc image (`data/SubaROM/subaru-navi.iso`), extracted firmware/maps (`data/extracted/`), and writable DVD build directories (`data/build/`).

---

## 2. Non-Negotiable Rules (Legal, Privacy & Hardware Safety)

1. **Never commit proprietary or generated data:**
   - Never add or commit disc images, firmware binaries, map/index files, OSM extracts, or rendered maps (`data/`, `*.iso`, `*.kwi`, `*.idx`, `*.osm`, `*.osm.gz`, `*.pbf`, `*.exe`).
   - All extracted files, test outputs, and build artifacts must be written exclusively under gitignored `data/`.
   - Always check `git status --ignored -s` before committing or finishing to confirm `!! data/` remains ignored.
2. **Never modify `data/SubaROM/subaru-navi.iso`:**
   - Access the original ISO strictly read-only via `OpenUDF` / `io.ReaderAt`.
   - Any file-patching utility (such as `PatchAllDataFile`) must refuse `.iso` paths and operate only on extracted copies under `data/build/`.
3. **Never commit personal location data or EXIF metadata:**
   - Never record personal addresses, house numbers, or GPS coordinates in `README.md`, `docs/`, `tools/`, or commit messages.
   - Before placing any hardware photo or screenshot into `docs/images/`, re-encode it (e.g. via Go `image.Decode` → `jpeg.Encode`) and verify zero `APP1` (`0xFF 0xE1`), `Exif`, or `GPS` metadata remains.
   - Never commit map/diagnostic screenshots showing personal coordinates.
4. **Hardware safety for target vehicle testing:**
   - Keep `LOADING.KWI`, `VERSION.TXT`, `SPEC.KWI`, `METADATA.KWI`, `INDEXDAT.KWI`, and `ALLDATA.KWI` Sector 0 untouched when building map/data test discs.
   - Note that `LOADING.KWI` runs from battery-backed volatile RAM (`+B`) and reloads from DVD on battery disconnect — avoid writing to internal non-volatile flash/EEPROM unless recovery is explicitly established.

---

## 3. Code & Tooling Standards

- **Zero external dependencies:** Keep `tools/kwi-inspect` and `tools/kiwi-inspect` on the **Go standard library only** (`go.mod` without third-party `require` blocks). Ask before introducing any external dependency.
- **Reuse existing decoders & encoders:** Extend `tools/kiwi-inspect` / `tools/kwi-inspect` cleanly rather than duplicating binary parsing or writing one-off scripts in the repository. Put temporary scratch probes in the agent's scratch directory and delete them afterward.
- **Keep functions focused:** Split non-trivial formats/pipelines into well-named helpers with explicit bounds checks (`io.ReaderAt`, length checks, 16-bit word-limit checks).
- **Windows / PowerShell 5.1 shell rules:**
  - Do not use bash-only `&&` or `||` chaining; use `;` and check `$LASTEXITCODE`.
  - Quote CLI arguments containing `;` (e.g. `"Zürich;Bahnhofstrasse;42"`).

---

## 4. Verification Discipline (How to Prove Work)

Every change must be verified at **three levels** before reporting success:

1. **Synthetic Unit Tests (no `data/` dependency):**
   - Unit tests in `*_test.go` must use purely synthetic in-memory or `t.TempDir()` fixtures so `go test` passes in any clean clone without `subaru-navi.iso`.
   - Run both modules after every code change:
     ```powershell
     cd tools\kiwi-inspect; go test -count=1 -v ./...
     cd ..\kwi-inspect; go test -count=1 -v ./...
     ```
2. **Bit-Exact Round-Trip & Real-ISO Validation:**
   - Format parsers/encoders must be proven bit-exact against real DVD payloads (`roundtrip`, `kir`, `search --roundtrip`).
   - Generated KIWI artifacts (`osm2kiwi`, `patch-alldata`) must self-verify through the repo's own decoders (`ParseParcelBytes`, `ParseRoutingBlock`, `OpenAddressIndex`, `VerifyPatchedAllData`).
3. **Visual Inspection for Graphical Outputs:**
   - Whenever modifying map rendering (`render.go`, `compare.go`), splash decoding (`splash.go`), or parcel clipping (`osm_convert.go`), inspect the generated `.png` directly to verify geometry, alignment, colors, and overlays.

---

## 5. Evidence-First Reverse Engineering & Documentation

- **Report only directly observed facts:** Only state offsets, hex values, symbol names, counts, and test results directly observed in files read/written or tool output in the current session. Clearly mark hypotheses as unverified.
- **Document milestones as you go:** When decoding a new structure or solving a format quirk (e.g. intra-sector directory alignment transitions or `4×4` super-parcels), document the exact binary layout and reproduction commands in `docs/` and update `README.md`.
- **Keep user communication concise and in the user's language** (German if the user writes in German; English for repository code and `docs/`). Always use clickable `file:///` links for referenced files.
