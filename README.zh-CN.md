<div align="center">

# 轻量级 VPN 节点一键脚本

[English](README.md) · [简体中文](README.zh-CN.md)

</div>

这套脚本使用**自己写的 Shadowsocks AEAD 服务端**（`ssserver.go`），不依赖 xray / v2ray / shadowsocks 等任何开源代理项目。服务端只使用 Go 标准库，编译后是单个静态二进制；`install.sh` 负责编译/安装、生成 systemd 服务，并输出一个可直接粘贴进 Clash 的订阅链接。

> 请仅在遵守所在地法律法规、且你拥有合法授权的网络与服务器环境中使用。

## 文件说明

| 文件 | 作用 |
| --- | --- |
| `ssserver.go` | 自研服务端源码：AES-128-GCM、HKDF-SHA1、SS AEAD 分块协议、TCP 转发 |
| `ssserver_test.go` | 单元测试：分块加解密往返、AAD 校验、nonce 自增、目标地址解析 |
| `install.sh` | 一键编译/安装、生成配置与订阅服务，输出 Clash 订阅链接 |
| `rules.yaml` | 默认 Clash 规则集（国内域名/IP 直连、常见国外域名走代理、广告 REJECT），代理组名为「年年自用」 |
| `status.sh` | 随时查看当前连接信息（等同安装完成时打印的内容） |
| `uninstall.sh` | 一键停止服务并清理所有安装产生的文件 |
| `bin/` | 已交叉编译好的 amd64 / arm64 / armv7 静态二进制，可跳过服务器上的 Go 编译 |
| `README.md` | 本文档的英文版 |

## 技术实现

- 协议：Shadowsocks AEAD，`aes-128-gcm`
- 密钥派生：`MD5(password)` 作为主密钥，`HKDF-SHA1(salt, masterKey, "ss-subkey")` 派生每连接子密钥
- 数据格式：每个连接先发 16 字节随机 salt，随后是加密分块（2 字节加密长度 + 密文 + 16 字节 GCM tag）
- 首个分块的 AAD 为 salt，后续分块 AAD 为空；读写方向各自维护独立 nonce 计数器
- 仅实现 TCP 转发（Clash 订阅中 `udp: false`），保持实现轻量
- 所有加密操作来自 Go 标准库 `crypto/aes`、`crypto/cipher`、`crypto/hmac`、`crypto/sha1`，没有自创加密算法
- 已通过 `go test`：分块加解密往返、salt 作为 AAD 的校验、nonce 自增、IPv4/域名目标解析均通过；并已交叉编译出 amd64 / arm64 / armv7 静态二进制

## 使用方法

把整个 `vpn-oneclick` 目录上传到 Linux 服务器，进入该目录后执行：

```bash
sudo bash install.sh
```

脚本会优先使用目录里的 `ssserver.go` 现场编译。安装完成后终端会打印：

```text
公网 IP      : 1.2.3.4
节点端口     : 43210
加密方式     : aes-128-gcm
密码         : xxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx
Clash 订阅   : http://1.2.3.4:9091/clash.yaml
节点链接     : ss://YWVzLTEyOC1nY206...@1.2.3.4:43210#VPN-Node
```

## 导入 Clash

订阅以 `mode: rule` 生成，代理组名为「年年自用」（含本节点与 DIRECT）。`rules.yaml` 会作为默认规则集嵌入订阅：国内域名/IP 与私网地址走 DIRECT，常见国外服务走代理，广告域名 REJECT，最后 `MATCH,年年自用` 兜底。要自定义规则，编辑与 `install.sh` 同目录的 `rules.yaml` 后重新运行安装脚本即可。

方式一（推荐）：Clash 客户端 → 订阅管理 → 添加订阅 → 粘贴 `Clash 订阅` 链接 → 启用。

方式二：复制 `节点链接`，在 Clash 中「从剪贴板导入」。Clash / Clash.Meta 均支持 `ss://`。

## 可选参数

```bash
# 自动获取公网 IP 失败时手动指定
sudo PUBLIC_IP=1.2.3.4 bash install.sh

# 指定节点端口和密码
sudo NODE_PORT=8388 PASSWORD=mysecret bash install.sh

# 已有预编译二进制，跳过 Go 编译
sudo SS_BINARY=/path/to/ssserver bash install.sh

# 指定源码路径
sudo SS_SOURCE=/path/to/ssserver.go bash install.sh

# 强制重新编译
sudo FORCE_REBUILD=1 bash install.sh
```

如果服务器没有 Go，脚本会尝试通过 apt / dnf / yum / apk 安装 Go 编译器（仅用于编译，不引入任何第三方代码）。如果你不想在服务器上装 Go，可以自行交叉编译：

```bash
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 GO111MODULE=off \
  go build -ldflags="-s -w" -o bin/ssserver-linux-amd64 ssserver.go
```

把生成的二进制放到脚本同目录的 `bin/` 下，安装脚本会自动使用它。

> 注意：`SS_BINARY` 指定的程序必须是本项目自研的服务端，参数格式为 `-port <端口> -password <密码>`。若系统里已有同名的其他 `ssserver`，请使用独立的 `bin/` 目录方式，避免误用。

## 服务管理

```bash
sudo bash status.sh                        # 查看当前连接信息（订阅链接、节点链接等）
systemctl status vpn-ss vpn-subscription   # 查看服务运行状态
systemctl restart vpn-ss                   # 重启节点
journalctl -u vpn-ss -f                    # 查看日志
```

## 卸载

```bash
sudo bash uninstall.sh
```

会停止并删除 `vpn-ss.service`、`vpn-subscription.service`、配置目录、订阅目录和自研二进制。

## 注意事项

- 服务器需开放节点端口（默认随机 10000-60000）和订阅端口（默认 `9091`）；脚本会尝试自动放行 ufw / firewalld，云厂商安全组需手动放行。
- 如果服务器没有公网 IPv4，请在安装前设置 `PUBLIC_IP` 为你的公网地址或域名。
- 当前只支持 TCP 代理，未实现 UDP relay 和任何流量混淆；如需抗检测能力需要额外开发。
- 请妥善保管输出的密码与订阅链接，避免泄露。
- Go 编译器只有在需要现场编译时才安装；如介意，请使用 `SS_BINARY` 或 `bin/` 预编译二进制方式。
