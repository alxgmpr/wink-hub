# Upstream submission: Wink Hub v1 device tree

`git format-patch` output against mainline `55b53566aca7` (2026-12-06). Nothing
has been sent.

| Patch | Subject | Goes to |
|---|---|---|
| 0001 | dt-bindings: vendor-prefixes: Add Wink Labs | DT maintainers |
| 0002 | dt-bindings: gpio: gpio-mxs: Allow gpio-line-names and GPIO hogs | GPIO and DT maintainers |
| 0003 | dt-bindings: net: bluetooth: brcm: Reference bluetooth-controller.yaml | Bluetooth and DT maintainers |
| 0004 | dt-bindings: arm: fsl: Add Wink Hub v1 | DT maintainers, Shawn Guo |
| 0005 | ARM: dts: mxs: Add Wink Hub v1 | i.MX maintainers |

Checks run on mainline:

- `checkpatch.pl --strict`: 0001–0004 are clean. 0005 has 2 warnings, both expected:
  - "does MAINTAINERS need updating": the mxs DTS directory is already covered.
  - The `ethernet-phy-idXXXX.XXXX` compatible pattern is reported as "undocumented".
- `dt_binding_check` on the changed schemas: clean.
- `dtbs_check` on imx28-wink-hub.dtb: clean. imx28-evk.dtb also stays clean.
- The only W=1 warnings are `unique_unit_address_if_enabled` on the pinctrl group nodes. Every mxs board gets these, because imx28.dtsi's pin groups use `@0`/`@1`.

## Before sending

1. **Use a real email.** The patches carry the GitHub noreply address in `From:` and
   `Signed-off-by:`. The kernel needs a real address that can receive mail. Rewrite
   both (`git commit --amend -s --reset-author` with `user.email` set, or edit the
   files), and only sign off if you agree to the Developer's Certificate of Origin.
2. **AI assistance.** These patches were prepared with an AI assistant. Read the
   kernel's current policy on AI-assisted contributions
   (Documentation/process/ and the subsystem's), and add whatever disclosure or
   tag it asks for.
3. **Boot-test this exact DTS.** It differs from `kernel/dts/imx28-wink-hub.dts`
   in this repo, which is the version that was tested on 6.18. See below.
4. **Rebase** onto the i.MX tree (`shawnguo/linux` `for-next`) or current
   mainline, and re-run the checks.

## Sending

```sh
git send-email --to=<from get_maintainer.pl> --cc=... 00*.patch
```

`scripts/get_maintainer.pl --no-rolestats 000[1-5]*.patch` lists:

- Rob Herring, Krzysztof Kozlowski, Conor Dooley (DT bindings)
- Linus Walleij, Bartosz Golaszewski (GPIO; patch 2)
- Marcel Holtmann, Luiz Augusto von Dentz (Bluetooth; patch 3)
- Shawn Guo, Sascha Hauer, Pengutronix Kernel Team, Fabio Estevam, Frank Li (i.MX)
- Lists: devicetree@vger.kernel.org, linux-gpio@vger.kernel.org,
  linux-bluetooth@vger.kernel.org, imx@lists.linux.dev,
  linux-arm-kernel@lists.infradead.org, linux-kernel@vger.kernel.org

Send each patch to the people that patch lists, and the cover letter to all of
them. The binding patches may be picked up separately from the DTS.

## Differences from the in-repo DTS

- Copyright: keeps the Freescale line from imx28-evk.dts and adds one for the author.
- Removes the test `bootargs` and site/bench comments; `chosen` has only `stdout-path`.
- `mac0` is `status = "disabled"`, because production units have no PHY, L1 or jack.
  `local-mac-address` is dropped.
- `local-bd-address` stays all zero. The bootloader is expected to fill it in.
- NAND partitions move under a `nand@0` child, with `#size-cells = <0>` on `&gpmi`, as
  mainline gpmi-nand now accepts. This clears a W=1 warning. 6.18 doesn't
  support the child node yet, so don't copy this back to the in-repo DTS.
- Wi-Fi compatible is `"brcm,bcm4334-fmac", "brcm,bcm4329-fmac"`, as the binding requires.
- The `&ssp0` compatible override is gone; imx28.dtsi already sets it.
- The disabled `&ssp2` node and its pin group are gone, since their purpose is unknown.
- The GPIO2_9/GPIO2_15 hogs have neutral names.
- Root nodes are sorted by name.
