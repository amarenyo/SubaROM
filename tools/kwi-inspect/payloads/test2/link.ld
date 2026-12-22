ENTRY(entry_pin_hook)

SECTIONS
{
    . = 0x80400000;

    .text : ALIGN(4)
    {
        KEEP(*(.text.entry))
        *(.text*)
    }

    .rodata : ALIGN(4)
    {
        *(.rodata*)
    }

    .data : ALIGN(4)
    {
        *(.data*)
    }

    .bss : ALIGN(4)
    {
        *(.bss*)
        *(COMMON)
    }

    /DISCARD/ :
    {
        *(.reginfo*)
        *(.MIPS.abiflags*)
        *(.pdr*)
        *(.eh_frame*)
        *(.comment*)
    }
}
