OUTPUT_FORMAT("elf32-tradlittlemips")
OUTPUT_ARCH(mips)
ENTRY(entry_pin_hook)

MEMORY
{
    FLASH    (rx)  : ORIGIN = 0x80400000, LENGTH = 0x0E8000  /* 928 KB inside b=03 */
    RAM_DATA (rw)  : ORIGIN = 0x81C80000, LENGTH = 0x080000  /* 512 KB initialized data */
    RAM_BSS  (rw)  : ORIGIN = 0x81D00000, LENGTH = 0x200000  /* 2 MB zero-init bss */
}

SECTIONS
{
    .text : {
        KEEP(*(.text.entry))
        KEEP(*(.text.boot))
        *(.text .text.*)
        . = ALIGN(4);
    } > FLASH

    .rodata : {
        *(.rodata .rodata.*)
        . = ALIGN(16);
    } > FLASH

    .data : ALIGN(16) {
        __data_start = .;
        *(.data .data.*)
        *(.sdata .sdata.*)
        *(.got .got.*)
        . = ALIGN(16);
        __data_end = .;
    } > RAM_DATA AT > FLASH

    __data_lma = LOADADDR(.data);
    __flash_end = LOADADDR(.data) + SIZEOF(.data);

    .bss (NOLOAD) : {
        . = ALIGN(4);
        __bss_start = .;
        *(.sbss .sbss.*)
        *(.bss .bss.*)
        *(COMMON)
        . = ALIGN(4);
        __bss_end = .;
    } > RAM_BSS

    /DISCARD/ : {
        *(.reginfo*)
        *(.MIPS.abiflags*)
        *(.pdr*)
        *(.eh_frame*)
        *(.comment*)
        *(.note*)
    }
}
