#!/usr/bin/env bash
# 轻量级 VPN 节点一键安装脚本
# 自研 Shadowsocks AEAD (AES-128-GCM) 服务端 + Clash 订阅
# 用法: sudo bash install.sh
#
# 可选环境变量:
#   PUBLIC_IP=1.2.3.4          手动指定公网 IP（自动获取失败时使用）
#   NODE_PORT=8388             手动指定节点端口（默认随机）
#   SUB_PORT=9091              订阅服务端口（默认 9091）
#   PASSWORD=xxxx              手动指定密码（默认随机生成 32 位十六进制）
#   SS_BINARY=/path/ssserver   直接使用预编译二进制，跳过 Go 编译
#   SS_SOURCE=/path/ssserver.go 指定 Go 源码路径（默认脚本同目录）
#   FORCE_REBUILD=1            强制重新编译

set -euo pipefail

RED='\033[0;31m'
GREEN='\033[0;32m'
YELLOW='\033[1;33m'
NC='\033[0m'

info()  { echo -e "${GREEN}[INFO]${NC} $*"; }
warn()  { echo -e "${YELLOW}[WARN]${NC} $*"; }
error() { echo -e "${RED}[ERROR]${NC} $*" >&2; exit 1; }

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"

SS_DIR="/etc/vpn-oneclick"
SUB_DIR="/opt/vpn-oneclick/subscription"
BIN_PATH="/usr/local/bin/vpn-ssserver"
SS_SERVICE="/etc/systemd/system/vpn-ss.service"
SUB_SERVICE="/etc/systemd/system/vpn-subscription.service"
SUB_PORT="${SUB_PORT:-9091}"
NODE_PORT="${NODE_PORT:-}"
PUBLIC_IP="${PUBLIC_IP:-}"
PASSWORD="${PASSWORD:-}"
SS_BINARY="${SS_BINARY:-}"
SS_SOURCE="${SS_SOURCE:-${SCRIPT_DIR}/ssserver.go}"

[ "$(id -u)" -eq 0 ] || error "请以 root 运行: sudo bash $0"
command -v systemctl >/dev/null 2>&1 || error "该脚本需要 systemd 系统"

detect_arch() {
  case "$(uname -m)" in
    x86_64|amd64)  echo "amd64" ;;
    aarch64|arm64) echo "arm64" ;;
    armv7l|armhf)  echo "armv7" ;;
    *) echo "unknown" ;;
  esac
}

ensure_deps() {
  local missing=()
  for c in curl unzip python3 base64; do
    command -v "$c" >/dev/null 2>&1 || missing+=("$c")
  done
  if [ "${#missing[@]}" -gt 0 ]; then
    info "安装依赖: ${missing[*]}"
    if command -v apt-get >/dev/null 2>&1; then
      apt-get update -qq
      apt-get install -y -qq "${missing[@]}"
    elif command -v dnf >/dev/null 2>&1; then
      dnf install -y "${missing[@]}" unzip
    elif command -v yum >/dev/null 2>&1; then
      yum install -y "${missing[@]}" unzip
    elif command -v apk >/dev/null 2>&1; then
      apk add --no-cache "${missing[@]}" unzip
    else
      error "无法自动安装依赖，请手动安装: ${missing[*]}"
    fi
  fi
}

install_go_if_needed() {
  command -v go >/dev/null 2>&1 && return
  info "未检测到 Go，尝试安装 Go 编译器（仅用于编译自研服务端）"
  if command -v apt-get >/dev/null 2>&1; then
    apt-get update -qq && apt-get install -y -qq golang-go
  elif command -v dnf >/dev/null 2>&1; then
    dnf install -y golang
  elif command -v yum >/dev/null 2>&1; then
    yum install -y golang
  elif command -v apk >/dev/null 2>&1; then
    apk add --no-cache go
  else
    error "请手动安装 Go，或设置 SS_BINARY 指向预编译二进制"
  fi
  command -v go >/dev/null 2>&1 || error "Go 安装失败，请设置 SS_BINARY"
}

get_public_ip() {
  if [ -n "$PUBLIC_IP" ]; then
    echo "$PUBLIC_IP"
    return
  fi
  local ip=""
  local url
  for url in https://api.ipify.org https://ifconfig.me/ip https://ipinfo.io/ip; do
    ip=$(curl -sS --max-time 5 "$url" 2>/dev/null | tr -d '[:space:]') || true
    [ -n "$ip" ] && break
  done
  if [ -z "$ip" ]; then
    ip=$(hostname -I 2>/dev/null | awk '{print $1}')
  fi
  [ -n "$ip" ] || error "无法获取公网 IP，请设置 PUBLIC_IP=你的IP"
  echo "$ip"
}

gen_password() {
  if [ -n "$PASSWORD" ]; then
    echo "$PASSWORD"
  else
    python3 -c 'import os,binascii; print(binascii.hexlify(os.urandom(16)).decode())'
  fi
}

gen_port() {
  if [ -n "$NODE_PORT" ]; then
    echo "$NODE_PORT"
  else
    python3 -c 'import random; print(random.randint(10000, 60000))'
  fi
}

install_server() {
  local arch
  arch=$(detect_arch)

  if [ -n "$SS_BINARY" ]; then
    [ -f "$SS_BINARY" ] || error "SS_BINARY 指向的文件不存在: $SS_BINARY"
    info "使用指定二进制: $SS_BINARY"
    if [ "$(readlink -f "$SS_BINARY" 2>/dev/null)" = "$(readlink -f "$BIN_PATH" 2>/dev/null)" ]; then
      info "二进制已是目标路径，跳过复制"
      chmod 755 "$BIN_PATH"
    else
      install -m 755 "$SS_BINARY" "$BIN_PATH"
    fi
    return
  fi

  local prebuilt="${SCRIPT_DIR}/bin/ssserver-linux-${arch}"
  if [ -x "$prebuilt" ]; then
    info "使用预编译二进制: $prebuilt"
    install -m 755 "$prebuilt" "$BIN_PATH"
    return
  fi

  [ -f "$SS_SOURCE" ] || error "找不到 Go 源码: $SS_SOURCE（请用 SS_SOURCE 指定，或提供 SS_BINARY）"
  install_go_if_needed

  # 总是重新安装，避免误用系统上已有的同名程序
  local tmp
  tmp=$(mktemp -d)
  cp "$SS_SOURCE" "${tmp}/ssserver.go"
  info "编译自研服务端（仅标准库，无第三方依赖）..."
  (
    cd "$tmp"
    CGO_ENABLED=0 GO111MODULE=off go build -ldflags="-s -w" -o "$BIN_PATH" ssserver.go
  ) || {
    rm -rf "$tmp"
    error "编译失败，请检查 Go 环境或提供 SS_BINARY"
  }
  rm -rf "$tmp"
  chmod 755 "$BIN_PATH"
  info "服务端已安装: $BIN_PATH"
}

write_subscription() {
  local ip="$1" port="$2" password="$3"
  mkdir -p "$SUB_DIR"
  cat > "${SUB_DIR}/clash.yaml" <<EOF
port: 7890
socks-port: 7891
allow-lan: false
mode: rule
log-level: info
external-controller: 127.0.0.1:9090

proxies:
  - name: "VPN-Node"
    type: ss
    server: ${ip}
    port: ${port}
    cipher: aes-128-gcm
    password: "${password}"
    udp: false

proxy-groups:
  - name: "年年自用"
    type: select
    proxies:
      - "VPN-Node"
      - DIRECT

EOF

  # 附加初始化规则：优先使用脚本同目录的 rules.yaml，否则用最小规则兜底
  RULES_FILE="${SCRIPT_DIR}/rules.yaml"
  if [ -f "$RULES_FILE" ]; then
    info "使用初始化规则: $RULES_FILE"
    cat "$RULES_FILE" >> "${SUB_DIR}/clash.yaml"
    echo "" >> "${SUB_DIR}/clash.yaml"
  else
    warn "未找到 rules.yaml，使用最小化默认规则"
    cat >> "${SUB_DIR}/clash.yaml" <<'RULESEOF'
rules:
  - MATCH,年年自用
RULESEOF
  fi

  cat > "${SUB_DIR}/serve.sh" <<EOF
#!/usr/bin/env bash
cd "${SUB_DIR}" || exit 1
exec python3 -m http.server ${SUB_PORT}
EOF
  chmod 755 "${SUB_DIR}/serve.sh"
}

write_services() {
  local port="$1" password="$2"
  cat > "$SS_SERVICE" <<EOF
[Unit]
Description=Custom Shadowsocks AEAD Server
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
ExecStart=${BIN_PATH} -port ${port} -password ${password}
Restart=on-failure
RestartSec=5
LimitNOFILE=65535

[Install]
WantedBy=multi-user.target
EOF
  chmod 600 "$SS_SERVICE"

  cat > "$SUB_SERVICE" <<EOF
[Unit]
Description=VPN Clash Subscription Server
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
ExecStart=${SUB_DIR}/serve.sh
Restart=on-failure
RestartSec=5

[Install]
WantedBy=multi-user.target
EOF

  systemctl daemon-reload
  systemctl enable vpn-ss.service vpn-subscription.service >/dev/null 2>&1 || true
  systemctl restart vpn-ss.service vpn-subscription.service
}

gen_ss_link() {
  local ip="$1" port="$2" password="$3"
  local cred
  cred=$(printf 'aes-128-gcm:%s' "$password" | base64 -w0 | tr '+/' '-_' | tr -d '=')
  printf 'ss://%s@%s:%s#VPN-Node' "$cred" "$ip" "$port"
}

open_firewall() {
  local port="$1"
  if command -v ufw >/dev/null 2>&1 && ufw status 2>/dev/null | grep -q '^Status: active'; then
    ufw allow "${port}/tcp" >/dev/null 2>&1 || true
    info "已放行 ufw 端口 ${port}"
  fi
  if command -v firewall-cmd >/dev/null 2>&1 && firewall-cmd --state >/dev/null 2>&1; then
    firewall-cmd --permanent --add-port="${port}/tcp" >/dev/null 2>&1 || true
    firewall-cmd --reload >/dev/null 2>&1 || true
    info "已放行 firewalld 端口 ${port}"
  fi
}

main() {
  info "开始安装自研轻量级 VPN 节点（Shadowsocks AEAD + Clash 订阅）"

  ensure_deps

  local ip port password
  ip=$(get_public_ip)
  port=$(gen_port)
  password=$(gen_password)

  install_server
  write_subscription "$ip" "$port" "$password"
  write_services "$port" "$password"
  open_firewall "$port"
  open_firewall "$SUB_PORT"

  local sub_link ss_link
  sub_link="http://${ip}:${SUB_PORT}/clash.yaml"
  ss_link=$(gen_ss_link "$ip" "$port" "$password")

  echo
  echo -e "${GREEN}==================== 安装完成 ====================${NC}"
  echo -e "公网 IP      : ${ip}"
  echo -e "节点端口     : ${port}"
  echo -e "加密方式     : aes-128-gcm"
  echo -e "密码         : ${password}"
  echo -e "Clash 订阅   : ${YELLOW}${sub_link}${NC}"
  echo -e "节点链接     : ${YELLOW}${ss_link}${NC}"
  echo
  echo -e "导入方式：Clash -> 订阅管理 -> 添加订阅 -> 粘贴上面的订阅链接"
  echo -e "或直接复制节点链接导入（Clash / Clash.Meta 均支持 ss://）"
  echo -e "${GREEN}==================================================${NC}"
  echo
  info "状态查看: systemctl status vpn-ss vpn-subscription"
  info "卸载: sudo bash uninstall.sh"
}

main "$@"
