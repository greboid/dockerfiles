# minimal

Alpine based bootc OS image with systemd, composefs and a sealed UKI, built
with apko and published to `git.mouse-lake.ts.net/osimage/minimal`.

## Update Drover without rebooting

Boot an image containing the live updater once. To stage the next OS image and
activate its Drover build, run

```sh
osimage-upgrade
osimage-upgrade --live drover
osimage-upgrade --live-status
```

Activation reads the finalized deployment offline. It checks Drover's APK
dependencies and launcher against the booted image, and refuses a lower state
format than the running build's. Changed systemd units are installed in
`/run/systemd/system` until the next reboot. It lets the daemon stop through its normal systemd shutdown
path, switches the CLI, and restarts whichever Drover services were active.
Docker keeps running. If startup or a socket readiness check fails, the
updater restores the previous binary and services. Run the live command again
after an interrupted activation to recover.

Repeat both upgrade commands when another image is available. Staging C while
running Drover B keeps B available until C passes its checks. A reboot selects
the Drover packaged in whichever OS deployment boots.

`osimage-upgrade --apply`, which the daily 04:00 timer runs, stages and
finalizes the next image, then compares its APKs and account files with the
booted image. If every changed package supports live updates, it activates them
and leaves the staged image for the next reboot. Otherwise, or if a live
activation fails, it reboots. `osimage-upgrade --reboot` always reboots into a
staged image.
