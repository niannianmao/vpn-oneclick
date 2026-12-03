<div align="center">

# Lightweight VPN Node One-Click Script

[English](README.md) · [简体中文](README.zh-CN.md)

</div>

This project uses a **custom-built Shadowsocks AEAD server** (`ssserver.go`). It does not depend on any open-source proxy project such as xray, v2ray or shadowsocks. The server uses only the Go standard library and compiles into a single static binary. `install.sh` handles compiling/installing, creating systemd services, and printing a Clash subscription URL you can paste directly into Clash.

> Use it only where permitted by local laws and regulations, and only on networks and servers you are authorized to use.

## Files

| File | Purpose |
| --- | --- |
| `ssserver.go` | Custom server source: AES-128-GCM, HKDF-SHA1, SS AEAD chunking, TCP relay |
| `ssserver_test.go` | Unit tests: chunk encrypt/decrypt round-trip, AAD validation, nonce increment, target parsing |
| `install.sh` | One-click compile/install, generates config and subscription service, prints the Clash subscription URL |
| `rules.yaml` | Default Clash rule set (Chinese sites direct, common foreign sites proxied, ads rejected); proxy group named `年年自用` |
| `status.sh` | Print current connection info (same as the output shown after installation) |
| `uninstall.sh` | Stop the services and remove all installed files |
| `bin/` | Prebuilt static binaries for amd64 / arm64 / armv7, skipping Go compilation on the server |
| `README.zh-CN.md` | Chinese version of this document |

## Technical Details

- Protocol: Shadowsocks AEAD, `aes-128-gcm`
- Key derivation: `MD5(password)` as the master key, `HKDF-SHA1(salt, masterKey, "ss-subkey")` derives the per-connection subkey
- Data format: each connection starts with a 16-byte random salt, followed by encrypted chunks (2-byte encrypted length + ciphertext + 16-byte GCM tag)
- The AAD of the first chunk is the salt, later chunks use empty AAD; read and write directions keep independent nonce counters
- TCP relay only (`udp: false` in the Clash subscription), keeping the implementation lightweight
- All crypto comes from Go standard library packages `crypto/aes`, `crypto/cipher`, `crypto/hmac`, `crypto/sha1` — no homegrown cryptography
- `go test` passes: chunk round-trip, salt-as-AAD validation, nonce increment, IPv4/domain target parsing; static binaries cross-compiled for amd64 / arm64 / armv7

## Usage

Upload the whole `vpn-oneclick` directory to your Linux server, enter it, and run:

```bash
sudo bash install.sh
```

The script compiles `ssserver.go` from the directory when possible. After installation, the terminal prints (actual output is in Chinese):

```text
公网 IP      : 1.2.3.4
节点端口     : 43210
加密方式     : aes-128-gcm
密码         : xxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx
Clash 订阅   : http://1.2.3.4:9091/clash.yaml
节点链接     : ss://YWVzLTEyOC1nY206...@1.2.3.4:43210#VPN-Node
```

Meaning: public IP, node port, cipher, password, Clash subscription URL, and node link.

## Import into Clash

The subscription is generated with `mode: rule` and a proxy group named `年年自用` (the node plus DIRECT). `rules.yaml` is embedded into the subscription as the default rule set: Chinese domains/IPs and private networks go DIRECT, common foreign services go through the proxy, ad domains are REJECTed, and `MATCH,年年自用` is the fallback. To customize the rules, edit `rules.yaml` in the same directory as `install.sh` and re-run the installer.

Option 1 (recommended): Clash client → Subscription management → Add subscription → paste the `Clash 订阅` URL → enable.

Option 2: copy the `节点链接` and use "Import from clipboard" in Clash. Both Clash and Clash.Meta support `ss://`.

## Optional Parameters

```bash
# Manually set the public IP when auto-detection fails
sudo PUBLIC_IP=1.2.3.4 bash install.sh

# Set the node port and password
sudo NODE_PORT=8388 PASSWORD=mysecret bash install.sh

# Use a prebuilt binary, skipping Go compilation
sudo SS_BINARY=/path/to/ssserver bash install.sh

# Specify the source file path
sudo SS_SOURCE=/path/to/ssserver.go bash install.sh

# Force a rebuild
sudo FORCE_REBUILD=1 bash install.sh
```

If the server has no Go, the script tries to install the Go compiler via apt / dnf / yum / apk (only for compiling, no third-party code). If you prefer not to install Go, you can cross-compile yourself:

```bash
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 GO111MODULE=off \
  go build -ldflags="-s -w" -o bin/ssserver-linux-amd64 ssserver.go
```

Place the resulting binary under `bin/` next to the scripts and the installer will use it automatically.

> Note: the program passed via `SS_BINARY` must be this project's custom server, with the argument format `-port <port> -password <password>`. If another `ssserver` already exists on the system, prefer the `bin/` directory approach to avoid using the wrong binary.

## Service Management

```bash
sudo bash status.sh                        # Show current connection info (subscription URL, node link, etc.)
systemctl status vpn-ss vpn-subscription   # Check service status
systemctl restart vpn-ss                   # Restart the node
journalctl -u vpn-ss -f                    # Follow logs
```

## Uninstall

```bash
sudo bash uninstall.sh
```

This stops and removes `vpn-ss.service`, `vpn-subscription.service`, the config directory, the subscription directory, and the custom binary.

## Notes

- Open the node port (random 10000-60000 by default) and the subscription port (`9091` by default) on the server. The script tries to allow them via ufw / firewalld; cloud provider security groups must be configured manually.
- If the server has no public IPv4, set `PUBLIC_IP` to your public address or domain before installation.
- Only TCP proxying is implemented — no UDP relay and no traffic obfuscation; resisting detection needs extra work.
- Keep the generated password and subscription URL private.
- The Go compiler is installed only when on-server compilation is needed; otherwise use `SS_BINARY` or a prebuilt binary in `bin/`.
