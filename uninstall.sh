#!/usr/bin/env bash
# 轻量级 VPN 节点一键卸载脚本（自研 Shadowsocks AEAD 服务端）
# 用法: sudo bash uninstall.sh

set -euo pipefail

RED='\033[0;31m'
GREEN='\033[0;32m'
YELLOW='\033[1;33m'
NC='\033[0m'

info()  { echo -e "${GREEN}[INFO]${NC} $*"; }
warn()  { echo -e "${YELLOW}[WARN]${NC} $*"; }
error() { echo -e "${RED}[ERROR]${NC} $*" >&2; exit 1; }

SS_DIR="/etc/vpn-oneclick"
SUB_DIR="/opt/vpn-oneclick"
BIN_PATH="/usr/local/bin/vpn-ssserver"
SS_SERVICE="/etc/systemd/system/vpn-ss.service"
SUB_SERVICE="/etc/systemd/system/vpn-subscription.service"

[ "$(id -u)" -eq 0 ] || error "请以 root 运行: sudo bash $0"

info "停止并禁用服务..."
systemctl stop vpn-ss.service vpn-subscription.service 2>/dev/null || true
systemctl disable vpn-ss.service vpn-subscription.service 2>/dev/null || true

info "删除 systemd 服务文件..."
rm -f "$SS_SERVICE" "$SUB_SERVICE"
systemctl daemon-reload

info "删除配置与订阅文件..."
rm -rf "$SS_DIR" "$SUB_DIR"

info "删除自研服务端二进制..."
rm -f "$BIN_PATH"

echo
echo -e "${GREEN}==================== 卸载完成 ====================${NC}"
echo -e "已移除："
echo -e "  - 服务: vpn-ss.service, vpn-subscription.service"
echo -e "  - 配置: ${SS_DIR}"
echo -e "  - 订阅: ${SUB_DIR}"
echo -e "  - 程序: ${BIN_PATH}"
echo -e "${GREEN}==================================================${NC}"
