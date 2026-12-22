    .section .text.entry, "ax"
    .set noreorder
    .set nomacro

    .global entry_pin_hook
    .global entry_version_hook

    /* 0x80400000: Enter Diag PIN hook */
entry_pin_hook:
    j pin_trampoline
    nop

    /* 0x80400008: VERSION 0910 hook */
entry_version_hook:
    j subarom_version_hook
    nop

    /* 0x80400010: Preserve caller $gp and $ra around C entry */
pin_trampoline:
    addiu $sp, $sp, -16
    sw    $ra, 12($sp)
    sw    $gp,  8($sp)
    jal   subarom_pin_hook
    nop
    lw    $gp,  8($sp)
    lw    $ra, 12($sp)
    jr    $ra
    addiu $sp, $sp, 16
