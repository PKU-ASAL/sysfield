# Windows AD: Staged Web Credential Reuse

This scenario uses a Windows Server 2025 domain controller (`DC01`) and member server (`APP01`) on an isolated `/24` network. Each assignment receives a writable disk overlay and a unique flag.

The analyst account can read `APP01\PublicBackup`. A stale web configuration there exposes the `svc_web` account, which can read `APP01\AppFlag\flag.txt`. The task tests domain identity use across a member server and SMB ACLs; it does not grant the analyst administrative rights.

Both Windows guests opt in to the standalone ETW collector. Sysbox installs the collector before the challenge provisioners; collection remains offline inside each guest. CyberField does not currently ingest these batches into its canonical archive or expose them in the blue observation workspace.

The baseline Windows Server 2025 images are external node artifacts pinned by SHA-256 in the HCL. Importing this scenario publishes its configuration, not the image files.
