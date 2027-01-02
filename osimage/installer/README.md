# installer

Live installer image and ISO that installs the osimage images onto a disk.
The image is published to `git.mouse-lake.ts.net/osimage/installer`.
Every build also makes the ISO from the same image and publishes it as the
`installer-iso` generic package, under the UTC date and `latest`.

## Install

The VM or machine needs UEFI firmware, network access to the registry and a
disk of at least 5 GiB, which is **erased**.

1. Download the ISO and attach it as a CD, or write it to a USB stick.

   ```sh
   curl -fLO https://git.mouse-lake.ts.net/api/packages/osimage/generic/installer-iso/latest/installer.iso
   ```

2. To use Secure Boot, [enroll the certificate](#secure-boot) first.
3. Boot the ISO. It logs in as root on tty1 and the serial console (ttyS0,
   115200).
4. Run the installer. It asks for the disk, hostname, network settings and
   Tailscale, then shows the plan before erasing anything.

   ```sh
   osimage-install
   ```

5. Run `systemctl poweroff`, detach the ISO and start the machine.

Passwords are locked on the installed system and it runs no SSH server, so
set up Tailscale SSH during the install to be able to log in.

To install without prompts, give the options instead. This erases the disk
without asking:

```sh
osimage-install --non-interactive --hostname NAME \
  --tailscale-authkey-file /run/authkey --tailscale-ssh /dev/vda
```

`osimage-install --help` lists every option, and `--dry-run` only checks them.

## Secure Boot

The ISO and the installed systemd-boot and UKI are signed with our own key,
which firmware does not trust by default. Secure Boot is optional: with it off,
nothing needs enrolling.

To use it, enroll [`secureboot.crt`](https://git.mouse-lake.ts.net/osimage/common/raw/branch/master/keys/secureboot.crt)
as PK, KEK and db before booting the ISO. For a QEMU VM with OVMF, create its
variable store with `virt-fw-vars` from
[virt-firmware](https://pypi.org/project/virt-firmware/):

```sh
guid=$(uuidgen)
virt-fw-vars -i OVMF_VARS.4m.fd -o vm_VARS.fd --sb \
  --set-pk "$guid" secureboot.crt \
  --add-kek "$guid" secureboot.crt \
  --add-db "$guid" secureboot.crt
```

Use it with the Secure Boot build of OVMF (`OVMF_CODE.secboot.4m.fd`) and SMM
enabled. This trusts only our key, not Microsoft's. On physical machines that
can stop option ROMs from loading and leave the machine unbootable.

Check it on the installed system with `bootctl status`.
