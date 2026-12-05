# Wink Hub v1: stock pin assignments

Sources, 2026-12-05:
- The pin table in the stock 2.6.35.3-flex-dvt kernel (`backup/mtd4_app-kernel.bin`, gzip payload at 0x415d, PAGE_OFFSET 0x80000000, `struct pin_desc` array at image offset 0x3b5ad8 (the "z-wave reset" entry), 24-byte entries).
- PINCTRL registers read with `devmem` on the running stock system (init=/bin/sh, no radio daemons running).

## Radio and control GPIOs (bank 1, LCD_Dxx pads)

| GPIO | Linux # | Pad | Stock label | Stock state |
|---|---|---|---|---|
| 1_6 | 38 | LCD_D06 | CL_RF_LINK_IRQ | out high |
| 1_7 | 39 | LCD_D07 | z-wave reset | input, pull-up |
| 1_8 | 40 | LCD_D08 | Lut_CC_button | out high |
| 1_9 | 41 | LCD_D09 | Zigbee_reset | out high |
| 1_10 | 42 | LCD_D10 | Lutron_reset | out high |
| 1_11 | 43 | LCD_D11 | Ethernet Reset | out high |
| 1_12 | 44 | LCD_D12 | Zigbee_INT | input |
| 1_13 | 45 | LCD_D13 | WiFi PWRDN | out high |
| 1_14 | 46 | LCD_D14 | BT PWRDN | out high |
| 1_15 | 47 | LCD_D15 | Reset Kidde | out high |
| 1_16 | 48 | LCD_D16 | Kidde Data | input |
| 1_17 | 49 | LCD_D17 | Eth INT | input |
| 1_18 | 50 | LCD_D18 | WiFi wake | out high |
| 1_19 | 51 | LCD_D19 | Kidde_RF_CLK | out high |
| 1_20 | 52 | LCD_D20 | Kidde GPIO | input (reads 0) |
| 1_21 | 53 | LCD_D21 | BT Post Wake | input |
| 1_22 | 54 | LCD_D22 | BT wake | out high |
| 1_23 | 55 | LCD_D23 | WiFi wake (second entry) | out high |

DOUT1 = DOE1 = 0x00CCEF40 matches the "out high" rows. PULL1 = 0x0FFFFFFF.

## Other GPIOs driven by stock

| GPIO | Pad | State | Note |
|---|---|---|---|
| 2_9 | SSP0_DETECT | out low | exported to sysfs as gpio73; purpose unknown |
| 2_15 | SSP1_DATA3 | out low | EVK FEC power enable (active low); U-Boot also drives it low |
| 3_8 | AUART2_RX | out high | EVK USB1 VBUS enable; not in the Wink pin table, left out of the DTS |
| 4_13 | ENET0_RX_CLK | out high | EVK PHY reset; not the Wink PHY reset, left out of the DTS |

## Peripherals

| Function | Pads (mux) | Stock drive | Mainline group |
|---|---|---|---|
| DUART (console) | I2C0_SCL/SDA (alt2) | 8 mA | custom `duart_pins_wink` |
| AUART0 Bluetooth, RX/TX/CTS/RTS | AUART0_* (func0) | 8 mA RX/TX | `auart0_pins_a` |
| AUART1 Z-Wave | AUART1_RX/TX (func0) | 8 mA | `auart1_2pins_a` |
| AUART2 Lutron | SSP2_SCK/MOSI (alt1) | 8 mA | `auart2_2pins_a` |
| AUART3 Kidde | SSP2_MISO/SS0 (alt1) | 8 mA | `auart3_2pins_a` |
| AUART4 Zigbee, RX/TX/CTS/RTS | SAIF0_BITCLK/SDATA0/MCLK/LRCLK (alt2) | 8 mA RX/TX | custom `auart4_pins_wink` |
| SSP0 Wi-Fi SDIO 4-bit | SSP0_DATA0-3, CMD, SCK (func0) | 8/12 mA | custom (no card detect) |
| SSP2 (target unknown) | SSP0_DATA4-7 (alt1: D0, D3, CMD, SCK) | 8 mA | custom `spi2_pins_wink` |
| PWM LEDs led-pwm0/1/2 | PWM0, PWM1, PWM3 (func0) | 8 mA | `pwm0_pins_a`, custom, `pwm3_pins_a` |
| GPMI NAND | GPMI_* incl. CE1N, RDY1 | | `gpmi_pins_a` + custom |
| FEC0 RMII | ENET0_MDC/MDIO/RX_EN/RXD0-1/TX_EN/TXD0-1, ENET_CLK | | `mac0_pins_a` (muxed by U-Boot, not by the stock kernel) |

## Raw register snapshot

```
MUXSEL0-13 (0x80018100..1d0): 00000000 0000F0F0 FFFFF000 FF55FFFF FF0C5500 00FF0E55
                               FFFFF000 3CFAAA30 FFFC0C00 00000000 0 0 0 0
DRIVE0-19 (0x80018300..430):  44444444 00000000 44444444 00064466 66666666 66666666
                               66666666 44446666 55555555 64440655 00445555 00004444
                               44554455 44444444 55440455 06454455 55455555 44644445
                               00040005 00000000
PULL0-4   (0x80018600..640):  01000000 0FFFFFFF 000081FF 50030000 000121DF
DOUT0-4   (0x80018700..740):  00000000 00CCEF40 00000000 00000100 00002000
DIN0-4    (0x80018900..940):  13130000 0FEFFFC0 000F017F 53E7013B 00102003
DOE0-4    (0x80018b00..b40):  00000000 00CCEF40 00008200 00000100 00002000
```

MUXSEL3 bank-1 pins 24-27 = alt1 and MUXSEL2 bank-1 pins 0-5 = func0 are not in the stock pin table (bootloader or EVK leftovers).
