# common

Shared build, seal and publish scripts and reusable workflows for the
osimage image repositories.

- `keys/`: the org repository signing key (`packages@<sha256>.rsa.pub`). The
  same key signs the packages, which name it `packages.rsa.pub` (a symlink), so
  `build-installer-iso.sh` can verify the live initramfs package.
- `repart.d/`: systemd-repart definitions for the installer ISO (ESP with the
  live UKI, squashfs root partition, El Torito catalog).

## Image signing

Published images are signed with the `IMAGE_SIGNING_KEY` secret, a sigstore
private key with an empty passphrase. Publishing fails without it. Create one with

```sh
skopeo generate-sigstore-key --output-prefix image-signing --passphrase-file /dev/null
```

The public key goes in `osimage-config`, whose `/etc/containers/policy.json`
makes bootc reject unsigned `osimage` images.

## Secure Boot signing

The UKIs in published `seal-uki` images and the installer ISO, and the
systemd-boot in those images, are signed with the `SECUREBOOT_PRIVATE_KEY`
secret, whose certificate is `keys/secureboot.crt`. To boot with Secure Boot
enabled, enroll that certificate in the firmware's db.
