<!-- coderabbit-ai-generated:v1 -->

# YWHA operations (English)

## Install in six steps

1. Extract the release. Target: Ubuntu Server 24.04 LTS with Docker Engine 27+, Compose 2.29+, Buildx, cgroup v2, Bash, Python 3, OpenSSL, curl and unzip. Reference: two vCPUs, 2 GiB RAM, 2 GiB swap and a 40 GB SSD.
2. Run `cp .env.example .env`. Keep the panel on its loopback bind unless you need a different bind. Open TCP 80 and TCP/UDP 443 for public sites. To reach the loopback panel, use `ssh -L 8443:127.0.0.1:8443 OPERATOR@VPS`.
3. Run `./ywha up` with access to Docker and system permissions to create the state directory.
4. Run `./ywha claim-token` on the host and keep the token private.
5. Open `https://localhost:8443` through the tunnel, or the address you configured. Compare the internal certificate fingerprint with `./ywha cert-fingerprint HOSTNAME`.
6. Claim the installation by choosing English, submitting the token and creating a password with at least 12 characters. Recover access later from the server with `./ywha reset-password`.

The worker runs as a non-root user with Docker socket access. **That access is equivalent to root on the host.** Neither the web service nor the proxy mounts the socket.

## Your first site

Zip the contents of `samples/faro-meridiano` or copy the folder to `import/` with permissions the service can read. Select **Publish project**, review the source, choose HTML / CSS / JS and a public directory, and submit a hostname you control. Set its A/AAAA records, then open **Domains** and **Check again**. YWHA shows **Open website** when the expected version answers over publicly trusted HTTPS.

HTML uses Caddy directly. PHP uses FrankenPHP; include a Composer lockfile for dependencies and declare writable paths for persistent data. Next.js requires npm or pnpm with a lockfile, with separate build and runtime variables. Rust uses a named binary, listens on `0.0.0.0:$PORT`, and needs `Cargo.lock`. Compose allows workloads from a restricted manifest, with a web service selected through `x-ywha`, `ywha.web=true`, or an exposed port. Compose deployments execute administrator code; use sources you trust.

The project detail shows the current version and most recent attempt. For a code update, select **Update project**. To restore an earlier version, use its history entry. Rollback restores files and code; changes already made to persistent data or external databases remain.

## Domains and diagnostics

Set public IPv4/IPv6 and the admin hostname in **Settings**. Verify the public admin certificate and sign in before running `YWHA_DISABLE_BOOTSTRAP=1 ./ywha up` to unpublish the initial 8443 port. To restore that port, run without the variable. Use the project log and `docker compose logs proxy worker` to investigate a failed deployment. Compare observed and expected records separately from TLS and application health.

## Maintenance

- Run `./ywha backup ARCHIVE [AGE_RECIPIENT]`. Publication, the panel and workloads pause to make the snapshot consistent. Keep backups private; they may contain credentials. Store the age secret key separately.
- Run `./ywha restore ARCHIVE [AGE_KEY_FILE]` to validate and restore. Keep enough free space for the extracted archive and previous state. Locally managed data is included; external databases and registry access have to be recovered separately.
- Extract a newer release beside the old one, share the same data and import directories, and run `./ywha update`. It takes a backup before rebuilding and checks Compose health. Use the binary compatible with the backup if rolling back a panel upgrade.
- Run `./ywha stop` to stop YWHA without removing state. Identify and stop the separate managed workloads if you are decommissioning the server. Delete state/volumes only after verifying your retained backup.

See [known limitations](DESVIOS.md), [versions](VERSOES.md) and [test evidence](../PROGRESS.md). The reference VPS, publicly trusted ACME and runtime architecture coverage are listed separately there.
