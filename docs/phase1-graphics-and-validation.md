# Phase 1: `GraphicDB` Splash Screens & `Program Block` Validation

This document covers the decoded loading screens (`img0`/`img1`) and the verified flash block checksum mechanism in `LOADING.KWI`.

## `GraphicDB` Loading Screens (`img0` & `img1`)

Both `KN24` and `KN26` embed two identical `153,600`-byte graphic slots (`img0` and `img1`).

### Binary Format
- **`0x000`–`0x7FF` (`2,048` bytes):** `256`-entry RGB palette (`8` bytes per entry):
  - `+0..+1`: `uint16 BE` palette index (`0..255`)
  - `+2..+4`: `0x00 0x00 0x00`
  - `+5..+7`: `R`, `G`, `B` (`8`-bit channels, verified visually on `KN24_img0.png`)
- **`0x800`–`0x83F` (`64` bytes):** `GraphicDB` header:
  - `0x800`–`0x82F`: `16`-bit byte-swapped ASCII strings (`"GraphicDB  V0564"`, `"2002-11-11 13:26"`)
  - `0x83C`–`0x83D`: `uint16 LE` width (`400`)
  - `0x83E`–`0x83F`: `uint16 LE` height (`240`)
- **`0x840`–...:** RLE pixel stream of `(uint8 colorIndex, uint8 runLength)` pairs until `400 × 240 = 96,000` pixels are emitted (terminated by `0xFF 0xFF`).
  - Observed decoded stream size: `99,436` RLE bytes (`96,000` pixels), displaying **"NOW LOADING — Software Loading, Don't turn off Power."**
  - On-device photo confirmation ([`hw-loading-screen.jpg`](images/hw-loading-screen.jpg)) shows the unit rendering the exact same blue splash artwork and `NOW LOADING` overlay with a green top progress bar right after a battery disconnect; see [Phase 1 on-device hardware observations](phase1-hardware-observations.md).

Reproduce locally into `data/extracted/kwi/`:

```powershell
cd tools\kwi-inspect
go run . splash ..\..\data\extracted\LOADING.KWI ..\..\data\extracted\kwi
```

## `Program Block` Flash Layout & Validation

Each firmware payload (`KN24_fw.bin` and `KN26_fw.bin`, `21,964,800` bytes) begins with an `8,192`-byte (`0x2000`) header region:
- `fw+0x0000`–`0x07FF`: `0xFF`-filled
- `fw+0x0800`, `0x0C00`, `0x1000`, `0x1400`: `4 × 1,024`-byte `Program Block` structures (`Block 0`/`1` and `Block 2`/`3` pairs)
- `fw+0x1800`–`0x1FFF`: `0xFF`-filled
- `fw+0x2000`–`0x14DA000`: Flash payload divided into `32` blocks (`b=00..31`) totaling `0x14D8000` bytes (`21,856,256` bytes), followed by trailing `0xFF` padding up to `0x14F2800`.

### `Program Block` Header Fields (`0x400` Bytes)
- `+0x000..+0x00F`: Title (`"Program Block   "`)
- `+0x010..+0x01F`: Target & revision (`"KN24000009100000"` or `"KN26000009100000"`)
- `+0x020..+0x027`: Build date (`"04/12/06"`)
- `+0x08C..+0x10F`: `33 × 4`-byte block descriptors
- `+0x110..+0x18F`: `32 × uint32 BE` per-block flash checksums (`b=00..31`)
- `+0x1D0..+0x24F`: `31 × uint32 BE` target flash addresses (`0x00150000`..`0x01556000`) followed by sentinel `0x80000000`
- `+0x250..+0x26F`: `32 × 1`-byte block flags (`0x01`)
- `+0x270..+0x2EF`: Secondary copy of the `31` flash addresses + `0x80000000`
- `+0x310..+0x38F`: `32 × uint32 BE` block sizes (`b=00..31`, summing to `0x14D8000`)
- `+0x3FC..+0x3FF`: `uint32 BE` header checksum

### Verified Checksum Algorithm (`sum32BE`)
Both the header checksum and all `32` flash block checksums use a **32-bit big-endian word sum modulo $2^{32}$**:

$$\text{checksum} = \left(\sum_{k=0}^{(N/4)-1} \text{BE\_uint32}(w_k)\right) \bmod 2^{32}$$

Verification results via `go run . progblock ..\..\data\extracted\LOADING.KWI`:
- **`KN24`:** `4/4` `Program Block` headers (`0x44552348` / `0x44562448`) and **`32/32` flash blocks** (`b=00..31`) **PASS** exact `sum32BE`.
- **`KN26`:** `4/4` `Program Block` headers (`0x59F4215E` / `0x59F5225E`) and **`32/32` flash blocks** (`b=00..31`) **PASS** exact `sum32BE`.
