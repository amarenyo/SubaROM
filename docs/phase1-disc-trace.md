# Disc rejection trace for revision 0910

## Observation and limits

The vehicle video shows "Bitte eine Karten-DVD einlegen." at 12 s and
"Die eingelegte Disk ist keine Karten-DVD." at 48 s. The second message
does not establish which sector, if any, the physical drive read.
The event handler and selector were tested separately. Matching the
selector to the resource remains an inference pending a renderer trace.

## UI resources

Offsets are relative to each platform firmware payload inside LOADING.KWI.
NEDD group 0x11 begins with 83 11 00 C3 11. The four observed bindings
use AC, slot, big-endian 16-bit text ID, 00, EC, slot. At table + 4 * ID
a big-endian 32-bit offset from TXTD points to a little-endian 16-bit
record length including its two bytes. The text follows immediately.

| Resource | KN24 | KN26 |
| --- | --- | --- |
| German NEDD | 0x9C0A41 | 0x9C0D05 |
| Offset table | 0x9842E5 | 0x9844EB |
| TXTD | 0xA6BDC7 | 0xA5807E |
| Slot 0, wrong disc | ID 0x733 at 0xA77946 | ID 0x734 at 0xA63C05 |
| Slot 1, communication error | ID 0x73E at 0xA77AE6 | ID 0x73F at 0xA63DA5 |
| Slot 2, read error | ID 0x749 at 0xA77C08 | ID 0x74A at 0xA63EC7 |
| Slot 11, insert disc | ID 0x795 at 0xA7845E | ID 0x796 at 0xA6471D |

## MIPSEL control flow

* CDFILE +0xA7C compares the six ISO descriptor bytes. At +0xFF4 the
  directory walker calls +0x3ABC with identifier, query and identifier
  length. It folds ASCII lowercase and accepts the version separator
  at +0x3B34 when the query has ended.
* At VA 0x49E035C0, 0x49E035CC and 0x49E035D4 the validator calls
  0x49E036B4 (LOADING), 0x49E03E5C (Version) and 0x49E03F08 (ALLDATA).
  The Version return register is overwritten by the next call. Its
  side effects may still be used elsewhere.
* 0x49E03FA8 opens ALLDATA. Failure takes the return path at 0x49E03FBC.
  0x49E03FE8 requests 2048 bytes. Read failure takes 0x49E0400C.
  Success reaches header extraction at 0x49E0402C. This isolated path
  does not compare the whole file length. Subsequent accesses to missing
  map data remain possible.
* 0x49E035E0 through 0x49E03604 set bit 0 for a nonnegative map result
  and bit 1 for a zero LOADING result at 0xD9901EE8. The routine at
  0x49E041D4 constructs a file list from these flags. Inclusion of
  INDEXDAT here is not proof that its contents were checked.
* 0x49E01458 reads the selected drive state. With drive 0 and state 0,
  0x49E01564 through 0x49E01588 select the status below. At 0x49E01894
  it is stored at payload +6. 0x49E018D8 through 0x49E018E0 submit
  event 0x3E0A. At KN24 fw+0x100D2E0 the same ID is paired with
  0x4C4C11E8. That handler calls 0x4C575568 and branches on additional
  application state. No unique text selection was established there.

| Injected failures (-1, otherwise 0) | Flags | Status |
| --- | --- | --- |
| None | 3 | 0 |
| LOADING only | 1 | 0 |
| Version only | 3 | 0 |
| ALLDATA only | 2 | 0x11 |
| All three | 0 | 0x0E |

These are simulated inputs. Status 0x11 and resource group 0x11 are
different fields. With flags zero, drive inputs 0x41, 0x43 and 0x45
also yielded the same status 0x0F. Input 0x60 yielded 0x10. The values
observed in the car are unknown.

## Event and screen selection

On KN24, fw+0xF4D000 maps to VA 0x4C400000. At fw+0x10CFF50 the
record contains LE16 0x3E0A, LE16 1 and LE32 0x4C583618. Action 0x120
at descriptor +8 indexes the table at 0x4C403A58 after subtracting
0x100. Entry 0x20 points to 0x4C40427C, calling 0x4C432330 with the
payload in a2. At 0x4C432410..0x4C43243C the halfwords at payload
offsets 4 and 6 supply index and value for base + 0x272 + 2*index.

| Probe | KN24 | KN26 |
| --- | --- | --- |
| Event record, firmware offset | 0x10CFF50 | 0x10D0258 |
| Base | 0xD9A4CE84 | 0xD9A4CE8C |
| Group 0x11 function | 0x4C5099E8 | 0x4C509778 |
| Selector probe start | 0x4C509F00 | 0x4C509C90 |

For index zero the selector reads the same halfword at base + 0x272.
With other inputs zero, event statuses 0x0E and 0x11 alone among
0..0x12 select zero on both platforms. Both reach the KN24 setter
call at 0x4C50A080 with a1 zero after the delay slot, consistent with
group 0x11 slot 0. Controls 0x0F and 8 select 1 and 2 respectively.
Even status zero selects zero when +0x6CC is 1 and +0x85A is 0x100,
or when +0x17C is 1 or 2 and +0x5C4 is 100 decimal.

At ATAPI +0x3338 injected opcodes 0x43, 0xA8 and 0xAD reach +0x3690,
+0x3464 and +0x3784 respectively. Opcodes 0x46 and 0xBE reach +0x3894
with s2 equal to 0x11. This local result has no established connection
to event status 0x11. The sense lookup at +0x1ABC..+0x1C6C maps
0x3000, 0x3A00 and 0x5300 to intermediate values 0, 0x61 and 0x45.
No explicit CD versus DVD comparison was identified in the tested
status and selector branches. The DVD command builder alone cannot
establish which commands ran during recognition.

## Reproduction

Run from tools/kwi-inspect with the readback described in
[the optical probe notes](phase1-optical-cd.md).

```powershell
$kwi = "../../data/build/cd-readback/LOADING.KWI"
go run . disc-trace $kwi ../../data/SubaROM/subaru-navi.iso
go run . disc-trace $kwi ../../data/build/cd-probe.iso
go run . disc-trace $kwi ../../data/build/dvd-root.udf
```

The bounded interpreter runs only selected integer instruction ranges,
including delay slots. Calls to the drive and validation functions are
stubbed. The first ISO root sector is checked for length-prefixed names.
The original and CD images passed the six-byte and six filename checks
on both platforms. Single-byte mutations of each signature position and
altered names were rejected. The UDF-only image failed the signature
check. Avoid using it as a vehicle baseline. This test neither mounts
the disc in the vehicle nor checks actual optical readability.

To isolate a physical read failure, compare a sector readback of the
burned CD with cd-probe.iso. A matching PC readback still leaves drive
compatibility and firmware policy open. A runtime trace of the drive
state, file-open results and notification would distinguish those paths.
