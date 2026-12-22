# Optical drive evidence and CD recognition probe

## Scope

The map DVD exposes ISO 9660 and UDF. An ISO 9660 reader can serve
either medium. The CD-R probe was rejected. Physical sector reads and boot ROM
behaviour remain unknown. A shared driver can contain commands unused by a particular
drive. Disc recognition, navigation database acceptance and firmware
loading are separate outcomes.

## Vehicle test record

The owner reported that the navigation unit successfully read a DVD+R DL
copy of the unmodified original ISO. The disc was rated 8x, 240 min,
8.5 GB. The original image measures 8,378,548,224 bytes (4,091,088
sectors of 2,048 bytes). The owner used Mac OS X 10.5 Terminal with
the image on the Desktop and ran the following command.

```sh
hdiutil burn -speed 4 -verifyburn ~/Desktop/subaru-navi.iso
```

The command requests 4x and verification. No separate verification log,
actual write speed, drive model, resulting book type or layer break was
recorded. No manual book type adjustment was reported.

| Medium and content | Observation |
| --- | --- |
| DVD+R DL, unchanged original ISO | Read successfully in the vehicle |
| DVD-R (4.7 GB single-layer), Test 1 patched `LOADING.KWI` + truncated 3.34 GB dual-format ISO | Booted from cold start; displayed `© 2004 SUBAROM CUSTOM CODE` ([Phase 3](phase3-custom-code-and-hardware.md)) |
| CD-R, minimal ISO with one map sector | [Wrong-disc message](phase1-disc-trace.md) |
| Rebuilt UDF-only image | Failed the host-side sector 16 probe |
| Modified map in a dual-format image | Pending vehicle test |

The positive DVD result establishes a baseline for this unit and burn
setup. The CD test changed both the medium and the database contents,
so it cannot isolate the cause of rejection. A successful read leaves
cold boot, modified data acceptance, address search and routing untested.
For the next map experiment, preserve both filesystems, verify the
updated file through both views, and compare against the unchanged DVD
while parked. Keep the original disc available and avoid forced reloads.

## Static evidence

Both KN24 and KN26 rev 0910 contain the following MIPSEL sequences.
Offsets below are module-relative. The optical command checks the
instruction patterns in both payloads without executing them.

* CDFILE Ver1.32 at firmware +0x155000. At +0xA7C through +0xAD0,
  six byte loads and comparisons expect 01 43 44 30 30 31. Each mismatch
  branches to +0xB10. The success path reads little-endian words at
  descriptor +0x8C and +0x84 (Type L path table LBA and path table
  size). The fallback at +0xB24 compares against sector 16.
  See [ISO 9660 descriptor layout](https://wiki.osdev.org/ISO_9660).
* ATAPI Ver41C1 at firmware +0x15A000. The packet builder at +0x32F8
  initializes a 12-byte buffer. At +0x3464, +0x3648, +0x3690 and +0x3784
  the immediate values A8, 42, 43 and AD are stored at packet byte zero.
  These correspond to READ(12), READ SUB-CHANNEL, READ TOC/PMA/ATIP
  and READ DVD STRUCTURE in the
  [Linux optical command definitions](https://github.com/torvalds/linux/blob/master/include/uapi/linux/cdrom.h).
  The value 46 at +0x386C is stored at byte five and is not evidence
  of a GET CONFIGURATION command. Full static call-graph inspection in
  [Phase 3](phase3-custom-code-and-hardware.md#2-static-atapi-0xad--reload-path-findings-kn24_fwbin)
  found no direct caller in `ATAPI` invoking `0xAD`, `0x43`, `0x42`, or `0x25`
  (the packet builder remains live for other opcodes); no conclusion about
  drive-internal firmware gating follows from these patterns.

## Build and verify

Run from the repository root with the original image present and an
existing data/build directory. Creation refuses to overwrite any file.

```powershell
Set-Location tools/kiwi-inspect
$disc = "../../data/SubaROM/subaru-navi.iso"
go run . build-test-cd $disc
go run . build-test-cd $disc --verify
& "C:/Program Files/7-Zip/7z.exe" t ../../data/build/cd-probe.iso
& "C:/Program Files/7-Zip/7z.exe" x ../../data/build/cd-probe.iso -o../../data/build/cd-readback -aos
Set-Location ../kwi-inspect
go run . optical ../../data/build/cd-readback/LOADING.KWI
go run . progblock ../../data/build/cd-readback/LOADING.KWI
```

The 46,942,208-byte ISO 9660 image preserves volume ID 464210-4771,
path table locations 1001 and 1002, root sector 1005 and LOADING.KWI
at sector 1018. It contains complete original LOADING.KWI, VERSION.TXT,
INDEXDAT.KWI, METADATA.KWI and SPEC.KWI plus only the original first
2048 bytes of ALLDATA.KWI. All six payloads were compared to the
read-only source. Independent extraction yielded eight matching program
headers and 64 passing block checks. Image SHA-256 is
D39DDAA9E7DDA84AC1007A63D294AE2507F6EBF1579C61F8C24D85692FBF796D.

This is a recognition probe with an intentionally incomplete database.
Use a finalized single-session Mode 1 data CD burned from the image.
Keep the original DVD available. Limit testing to normal media exchange
while parked. Do not force a reload or initiate an update. A map error
alone cannot distinguish unreadable media from missing data. The loaded
software may already be resident in RAM. A successful recognition test
does not establish boot support. A UDF-only DVD also needs separate
validation because it lacks the CD001 descriptor expected on this path.
