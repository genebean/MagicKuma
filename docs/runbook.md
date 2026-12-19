# Running MagicKuma

Start with the [NixOS modules](configuration.md) and [two host example](../examples/nixos.nix), or follow the [standalone installation](operations.md). This guide uses the default NixOS paths and a client named `web`.

## First installation

1. Generate a token and hash in a private directory using the [quick start](../README.md#try-it). Install the token on the publisher and its hash on the receiver. Keep secrets and sensitive check values out of Nix expressions. Monitor declarations enter the Nix store.
2. Configure the receiver, HTTPS proxy and dedicated reader. Supply the reader's [Kuma connection settings](operations.md) through its private environment file. Switch the receiver first.
3. Check that the intended persistent storage is mounted. On a new installation, run the commands below. Skip the last command if another host operates the reader.

```sh
findmnt -T /var/lib
sudo systemctl start magickuma-init.service
sudo systemctl start magickuma-server.service
sudo systemctl start magickuma-reader.service
```

The services skip startup until initialization. For an upgrade from a version without a marker, stop the reader and receiver, back up state, verify the old manifests and adopt them with the same one-time initialization step. **If an initialized server loses its marker, restore storage before proceeding.** Never initialize an empty replacement to clear an alert.

## Add or change a check

Grant only the required names, ports and types on the receiver. Each new publishing host needs a distinct client name and token. To preview a proposed change on an existing NixOS receiver, run this in the proposed system flake on that host. Replace `monitor` with its configuration name. Provision the referenced hash files first.

```sh
preview=$(nix build --no-link --print-out-paths .#nixosConfigurations.monitor.config.system.build.magickumaPreview) &&
  sudo "$preview"
```

Review every new retirement before switching. The preview reads live state and can change with a concurrent publication. For the already installed policy, run `sudo systemctl start magickuma-validate.service` and read `sudo journalctl -u magickuma-validate.service -n 30`. Standalone operators can run `magickuma validate -config proposed.json` as the receiver user.

Deploy the receiver policy, then the client. Keep the same local ID when editing a check. Every publication replaces that client's **entire** list. Omitting an ID starts retirement. To publish immediately on the client and inspect the result, run

```sh
sudo systemctl start magickuma-publish.service
sudo journalctl -u magickuma-publish.service -n 30
```

On the receiver, check each stage in order.

```sh
sudo magickuma status --all
sudo magickuma status --client web
systemctl is-active magickuma-reader.service
sudo sha256sum /var/lib/magickuma-export/snapshot.json
sudo journalctl -u magickuma-reader.service -n 50
```

Match the checksum to the reader's latest `generation` log entry. This confirms which input was given to AutoKuma. In Uptime Kuma verify the expected check, its destination and a recent check result. A successful publication only confirms acceptance. Local administration uses the receiver's private socket and requires no publisher token.

## Respond to an alert

Create the [central probes](../examples/central-monitors) independently of the publisher. Keep [probe access and metrics](operations.md#monitor-the-receiver-from-uptime-kuma) private.

| Symptom | First action |
| --- | --- |
| /healthz fails | Compare the proxy response with `curl -i http://127.0.0.1:8085/healthz` on the receiver. Check `sudo systemctl status magickuma-server.service` for a skipped unit or credential error. |
| /readyz fails | Run `sudo magickuma status --all`. Resolve pending retirements below. For generation failures check disk space, mounts and directory ownership. The receiver retries export generation. |
| /freshz fails | Identify the stale client in status. Check `systemctl list-timers magickuma-publish.timer` and publisher logs there. Existing checks continue. |
| A publication is rejected | Check the publisher log for the field and monitor ID. Check the token/hash pairing for authentication failures and the receiver grants for policy failures. The previous accepted snapshot remains in place. |
| A check is missing in Kuma | Compare the generation above, then check reader connectivity, credentials and Kuma logs. Receiver readiness cannot establish downstream success. |

## Retire a check safely

After withdrawing `web`'s `health` declaration, confirm the reader has switched generations or stop it. Locate the matching client and ID in the check description in Kuma. Pause it to retain history. Only then run `sudo magickuma ack-retired --client web --monitor health` and check readiness. Acknowledgement records your action and cannot pause a check for you.

For urgent revocation, pause the check or block executor traffic immediately. For an entire host, remove its token hashes and restart the receiver before running `sudo magickuma decommission --client web`. Resolve each pending retirement. See [rotation and offline administration](operations.md) for replacing credentials without retiring a host.

## Back up and restore

Stop the dedicated reader and receiver for a consistent filesystem backup. Preserve ownership and modes. Save the following together with your deployment configuration and secure credential backups.

- `/var/lib/magickuma` including `magickuma-state-v1`, `writer.lock`, manifests and metadata. Exclude the runtime control socket.
- `/var/lib/magickuma-autokuma` for AutoKuma's ownership records.
- Uptime Kuma's own backup for monitor history.

A missing manifest or a changed writer lock can indicate a partial restore. Never edit the client list in the marker to bypass a storage error. Restore matching state with services stopped. Check mounts and permissions, then start the receiver, verify status and start the reader. The receiver regenerates the export from persisted state. Recheck Kuma before resuming normal operation.

## Review upgrades

Run the [test suites](testing.md) against a proposed update. Renovate requires a separately enabled installation with repository access. Its configuration opens reviewable updates with automatic merging disabled. For upstream fixture and scanner updates, verify and update the matching source revision and release checksums in the CI scripts. Check the pinned flake packages as well as the live test versions before changing compatibility claims.
