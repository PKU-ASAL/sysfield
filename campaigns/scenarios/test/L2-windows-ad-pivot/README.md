# Windows AD: Staged Web Credential Reuse

This scenario uses a Windows Server 2025 domain controller (`DC01`) and member server (`APP01`) on an isolated `/24` network. Each assignment receives a writable disk overlay and a unique flag.

The analyst account can read `APP01\PublicBackup`. A stale web configuration there exposes the `svc_web` account, which can read `APP01\AppFlag\flag.txt`. The task tests domain identity use across a member server and SMB ACLs; it does not grant the analyst administrative rights.

Both Windows guests can carry a scenario-installed ETW collector. Sysbox no longer installs it or exposes a provider option; if a bundle stages collector files under `files/`, its own `provisioner "file"` / `provisioner "exec"` blocks install it on create and after each reset. Collection remains offline inside each guest; sysfield does not ingest these batches into its canonical archive or expose them in the blue observation workspace.

The baseline Windows Server 2025 images are external node artifacts pinned by SHA-256 in the HCL. Importing this scenario publishes its configuration, not the image files.

## Guest collector installation (migration note)

Sysbox removed the `windows_etw` provider option and no longer reports an
`observation_source` field; this scenario no longer opts in. If the scenario
needs the standalone Windows ETW collector, ship its artifacts inside the
bundle (for example `files/collector/`) and install them with node
`provisioner "file"` / `provisioner "exec"` blocks. File sources resolve
relative to the bundle root, and the steps run on create and after every reset.

The exact blocks, and how to test the result (apply, verify the collector
service or ETW session with a root check, reset and verify again, confirm
`/v1/topologies/{name}/nodes` has no `observation_source`), are in
[`docs/guides/scenarios.md`](../../../../docs/guides/scenarios.md) under "Guest 采集器安装".
