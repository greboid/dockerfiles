# Live Drover updates from a staged OS image

## Intended behavior

The OS image remains the release artifact. Stage an image with `osimage-upgrade`, then run a proposed `osimage-upgrade --live drover` to activate the Drover build from that exact deployment. The second command works offline. It updates the CLI, daemon, and Docker network plugin together, restarting the two Drover services while Docker and the rest of the host keep running.

| Operation | Booted OS | Staged OS | Drover in use |
| --- | --- | --- | --- |
| Boot A | A | — | A |
| Stage B and activate its Drover | A | B | B |
| Stage C | A | C | B |
| Activate C successfully | A | C | C |
| Alternatively, C fails activation | A | C | B |
| Reboot into C | C | — | C from the booted image |

This needs one initial image rollout and reboot to install the updater and launcher. Later Drover releases can use the live path whenever they are compatible with the booted system.

## Implementation

1. **Resolve the staged image.** Add the live operation to the `osimage-upgrade` package. Its existing wrapper tracks finalization using `/run/composefs/staged-deployment`. First verify in a VM how the pinned bootc 1.17.5 build identifies that deployment and exposes its contents read-only after finalization. Demonstrate that the updater can read a known file from B, then C, with the registry disconnected. Treat the marker as a deployment identifier until its format and resolution are verified. If this build lacks a usable read interface, integrate payload capture into staging, keyed to the verified immutable image identity. This is the first implementation gate.

2. **Give all callers one entry point.** In the Drover APK, install the packaged executable under `/usr/libexec/drover/` and a small launcher at the existing `/usr/bin/drover` path. The launcher executes the selected live binary when present and otherwise executes the packaged binary. Preserve arguments, environment, signals, and exit status with `exec`. Both existing systemd units already call this path. The same selection therefore applies to interactive commands and later service restarts.

3. **Declare which releases can run live.** Generate a manifest in the image with the Drover APK version and revision, executable digest, architecture, required host package versions, and fingerprints of its units and relevant integration files. Start conservatively with the runtime constraints in the Drover APK, including Docker CLI, Compose, Git, rsync, and Tailscale. Compare them with the **booted** image. Separately require compatibility between the active and candidate Drover releases for persisted state, outstanding moves, and peer communication. A release that requires an irreversible migration or unverified integration change waits for a full deployment. Report the specific reason and leave the active release running.

4. **Prepare the candidate independently of the staging area.** Copy the verified executable and manifest into a root-owned directory keyed by digest. Keep the active selector and transaction record under `/run/osimage-upgrade/drover/` so a live selection expires at reboot. Verify that the executable location permits execution on the target image. If `/run` is mounted `noexec`, use an executable root-owned cache under `/var/lib/osimage-upgrade/` and keep only the selector and transaction state in `/run`. Retain the previous executable until the transaction finishes. Superseding B with C must never invalidate a running B or prevent B from restarting.

5. **Activate and verify.** Serialize wrapper-driven staging, finalization, and live activation with one lock. Capture the staged identity and recheck it before switching. An absent or superseded target produces an explicit result. An already active digest is a no-op. Record the previous selection and which services are running. Quiesce new Drover work, let an in-flight move finish or defer the update, then stop the daemon before the plugin. Atomically switch the selector, start the previously running plugin, verify its Docker plugin handshake, then start the previously running daemon and check readiness. Verify the running executable digest for each restarted service. Keep Docker running throughout. Define a read-only daemon readiness probe during implementation if the existing interface cannot supply one.

6. **Recover and report.** If either service fails its check, stop the candidate services, restore the previous selector, restart the previously running units, and verify their health. Leave the staged OS available for the next boot. Record transaction progress before changing the selector or services so a retry can recover after updater termination. Add a status view showing booted and staged image identities, active Drover version and digest, and the last activation or rollback result. Surface rollback failure explicitly.

## Operator workflow and scheduling

Keep plain `osimage-upgrade` as stage-and-finalize, and have `--live drover` consume the already staged deployment without fetching another image. Preserve `--check`, `--download-only`, and the existing reboot behavior of `--apply`. The enabled daily service currently invokes `--apply` at 04:00. Hosts intended to run through multiple staged releases without rebooting need a timer policy that stages and attempts live Drover activation, with full OS reboots scheduled separately. Make that policy an explicit rollout choice.

## Acceptance tests

- Boot A in a VM built with the production composefs and sealed UKI settings. Stage B, disconnect the registry, and activate B. Verify the CLI, daemon, and plugin use B, an existing container stays reachable, and Docker's main PID and the kernel boot ID stay the same.
- Stage C, restart both Drover units before activating C, and confirm B still works. Activate C, repeat the command, and verify the second call causes no service restart.
- Stage a C that requires a newer host dependency. Verify B stays active on A and the updater identifies the incompatible dependency. Repeat with a changed unit and an incompatible state format.
- Exercise an in-flight move, overlapping stage and activation requests, and updater termination on either side of the selector switch. Inject plugin and daemon startup failures separately. Verify recovery to B and check Docker networking after each case.
- Reboot into C and verify both services use the packaged C executable. Boot the rollback image and verify it selects its own Drover. Check the timer policy on both a standard host and a host enrolled for live updates.

## Rollout

Prototype staged-content access first. Then change the Drover and osimage-upgrade package recipes, publish them, and bump their pins in `apko.yaml`. Validate the sequence above on a disposable host before enabling a live-update timer. Keep the initial scope to Drover because its static binary, two services, and host dependencies give this feature a bounded compatibility contract.
