    .section .text.entry, "ax"
    .set noreorder
    .set nomacro

    .global entry_pin_hook
    .global entry_version_hook
    .global subarom_hw_soft_reload
    .global subarom_hw_watchdog_reboot

    /* 0x80400000: Enter Diag PIN hook (called via jalr from KN24/KN26) */
entry_pin_hook:
    j pin_trampoline
    nop

    /* 0x80400008: VERSION "0910" hook (called via trampoline at 0x49E04A80) */
entry_version_hook:
    j version_trampoline
    nop

    /* 0x80400010: Preserve caller $gp and $ra around version hook (O32 home area 0..15, no .data/.bss!) */
version_trampoline:
    addiu $sp, $sp, -24
    sw    $ra, 20($sp)
    sw    $gp, 16($sp)
    jal   subarom_version_hook
    nop
    lw    $gp, 16($sp)
    lw    $ra, 20($sp)
    jr    $ra
    addiu $sp, $sp, 24

    /* Preserve caller $ra, $gp, $s0..$s7 around PIN check (O32 home area 0..15, no .data/.bss!) */
pin_trampoline:
    addiu $sp, $sp, -64
    sw    $ra, 52($sp)
    sw    $gp, 48($sp)
    sw    $s7, 44($sp)
    sw    $s6, 40($sp)
    sw    $s5, 36($sp)
    sw    $s4, 32($sp)
    sw    $s3, 28($sp)
    sw    $s2, 24($sp)
    sw    $s1, 20($sp)
    sw    $s0, 16($sp)

    jal   subarom_pin_check
    nop

    /* v0 == 2 -> launch DOOM bare-metal (PIN 666666) */
    ori   $t0, $zero, 2
    beq   $v0, $t0, launch_doom_baremetal
    nop

    /* v0 == 3 -> instant soft-reload from DVD (PIN 999999) */
    ori   $t0, $zero, 3
    beq   $v0, $t0, subarom_hw_soft_reload
    nop

    /* Otherwise return v0 (0 = factory Diag 014220, 1 = reject) cleanly */
    lw    $s0, 16($sp)
    lw    $s1, 20($sp)
    lw    $s2, 24($sp)
    lw    $s3, 28($sp)
    lw    $s4, 32($sp)
    lw    $s5, 36($sp)
    lw    $s6, 40($sp)
    lw    $s7, 44($sp)
    lw    $gp, 48($sp)
    lw    $ra, 52($sp)
    jr    $ra
    addiu $sp, $sp, 64

    /*
     * Bare-metal DOOM startup:
     * 1. Disable all CPU interrupts (CP0 Status = 0) so OS ISRs/GiOS VSYNC stop.
     * 2. Switch to dedicated 512 KB SDRAM stack at 0x82FFFFF0.
     * 3. Copy .data from FLASH LMA (__data_lma) to RAM VMA (__data_start..__data_end).
     * 4. Zero .bss (__bss_start..__bss_end) in SDRAM while feeding PIOE14 watchdog.
     * 5. Jump to subarom_doom_main().
     */
launch_doom_baremetal:
    mtc0  $zero, $12
    nop
    nop
    nop

    /* Dedicated 512 KB stack top: 0x82FFFFF0 */
    lui   $sp, 0x8300
    addiu $sp, $sp, -16

    /* Feed PIOE14 watchdog immediately */
    lui   $t8, 0xAF00
    lhu   $t9, 0x0086($t8)
    xori  $t9, $t9, 0x4000
    sh    $t9, 0x0086($t8)

    /* Copy .data: src = __data_lma, dst = __data_start, end = __data_end */
    lui   $t0, %hi(__data_lma)
    addiu $t0, $t0, %lo(__data_lma)
    lui   $t1, %hi(__data_start)
    addiu $t1, $t1, %lo(__data_start)
    lui   $t2, %hi(__data_end)
    addiu $t2, $t2, %lo(__data_end)
copy_data_loop:
    beq   $t1, $t2, copy_data_done
    andi  $t4, $t1, 0x3FFF
    bne   $t4, $zero, copy_data_nofeed
    nop
    lhu   $t9, 0x0086($t8)
    xori  $t9, $t9, 0x4000
    sh    $t9, 0x0086($t8)
copy_data_nofeed:
    lw    $t3, 0($t0)
    addiu $t0, $t0, 4
    sw    $t3, 0($t1)
    j     copy_data_loop
    addiu $t1, $t1, 4
copy_data_done:

    /* Feed PIOE14 watchdog before zeroing .bss */
    lhu   $t9, 0x0086($t8)
    xori  $t9, $t9, 0x4000
    sh    $t9, 0x0086($t8)

    /* Zero .bss: ptr = __bss_start, end = __bss_end */
    lui   $t1, %hi(__bss_start)
    addiu $t1, $t1, %lo(__bss_start)
    lui   $t2, %hi(__bss_end)
    addiu $t2, $t2, %lo(__bss_end)
zero_bss_loop:
    beq   $t1, $t2, zero_bss_done
    andi  $t4, $t1, 0x3FFF
    bne   $t4, $zero, zero_bss_nofeed
    nop
    lhu   $t9, 0x0086($t8)
    xori  $t9, $t9, 0x4000
    sh    $t9, 0x0086($t8)
zero_bss_nofeed:
    sw    $zero, 0($t1)
    j     zero_bss_loop
    addiu $t1, $t1, 4
zero_bss_done:

    /* Feed PIOE14 watchdog once more and enter C main */
    lhu   $t9, 0x0086($t8)
    xori  $t9, $t9, 0x4000
    sh    $t9, 0x0086($t8)

    jal   subarom_doom_main
    nop

    /* If subarom_doom_main ever returns, perform clean watchdog reboot */
subarom_hw_watchdog_reboot:
    mtc0  $zero, $12
    nop
    nop
    nop
reboot_halt:
    j     reboot_halt
    nop

    /*
     * Instant software reload from DVD (PIN 999999):
     * Disable interrupts first so background timer ISR stops feeding PIOE14,
     * clear running RAM version signature at 0x80016800/0xA0016800,
     * write reload magic 0xAA551234 to 0x800E4400/0xA00E4400,
     * then halt so IC106 resets in ~300 ms and reloads LOADING.KWI from DVD.
     */
subarom_hw_soft_reload:
    mtc0  $zero, $12
    nop
    nop
    nop

    lui   $t0, 0x8001
    sw    $zero, 0x6800($t0)
    lui   $t0, 0xA001
    sw    $zero, 0x6800($t0)

    lui   $t1, 0xAA55
    ori   $t1, $t1, 0x1234
    lui   $t0, 0x800E
    sw    $t1, 0x4400($t0)
    lui   $t0, 0xA00E
    sw    $t1, 0x4400($t0)

reload_halt:
    j     reload_halt
    nop
