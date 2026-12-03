#!/usr/bin/env bash
# 查看当前 VPN 节点连接信息（等同安装完成时打印的内容）
# 用法: sudo bash status.sh

set -euo pipefail

SS_SERVICE="/etc/systemd/system/vpn-ss.service"
SUB_SERVICE="/etc/systemd/system/vpn-subscription.service"
SUB_DIR="/opt/vpn-oneclick/subscription"

[ "$(id -u)" -eq 0 ] || { echo "请以 root 运行: sudo bash $0" >&2; exit 1; }

# 从 vpn-ss.service 的 ExecStart 中解析端口与密码
EXEC_LINE=$(grep -m1 '^ExecStart=' "$SS_SERVICE" 2>/dev/null || true)
PORT=$(printf '%s\n' "$EXEC_LINE" | sed -n 's/.*-port[[:space:]]\([0-9]*\).*/\1/p')
PASSWORD=$(printf '%s\n' "$EXEC_LINE" | sed -n 's/.*-password[[:space:]]\([^[:space:]]*\).*/\1/p')

# 订阅端口：优先从 serve.sh 读取，兼容旧版从服务文件读取
SUB_PORT=""
if [ -f "${SUB_DIR}/serve.sh" ]; then
  SUB_PORT=$(grep -oE 'http\.server[[:space:]]+[0-9]+' "${SUB_DIR}/serve.sh" 2>/dev/null | awk '{print $2}' | head -n1)
fi
if [ -z "$SUB_PORT" ]; then
  SUB_PORT=$(grep -m1 '^ExecStart=' "$SUB_SERVICE" 2>/dev/null | grep -oE 'http\.server[[:space:]]+[0-9]+' | awk '{print $2}' || true)
fi
SUB_PORT="${SUB_PORT:-9091}"

[ -n "$PORT" ] || { echo "无法从 $SS_SERVICE 解析节点端口" >&2; exit 1; }
[ -n "$PASSWORD" ] || { echo "无法从 $SS_SERVICE 解析密码" >&2; exit 1; }

# 公网 IP：订阅文件里已写入安装时的 IP，优先使用；否则实时获取
IP=""
if [ -f "${SUB_DIR}/clash.yaml" ]; then
  IP=$(grep -m1 '^[[:space:]]*server:' "${SUB_DIR}/clash.yaml" 2>/dev/null | awk '{print $2}')
fi
if [ -z "$IP" ]; then
  IP=$(curl -sS --max-time 5 https://api.ipify.org 2>/dev/null || true)
fi
IP="${IP:-未知}"

CRED=$(printf 'aes-128-gcm:%s' "$PASSWORD" | base64 -w0 | tr '+/' '-_' | tr -d '=')

SS_STATUS=$(systemctl is-active vpn-ss 2>/dev/null || echo unknown)
SUB_STATUS=$(systemctl is-active vpn-subscription 2>/dev/null || echo unknown)

echo
echo "==================== 当前连接信息 ===================="
echo "公网 IP      : ${IP}"
echo "节点端口     : ${PORT}"
echo "订阅端口     : ${SUB_PORT}"
echo "加密方式     : aes-128-gcm"
echo "密码         : ${PASSWORD}"
echo "Clash 订阅   : http://${IP}:${SUB_PORT}/clash.yaml"
echo "节点链接     : ss://${CRED}@${IP}:${PORT}#VPN-Node"
echo "------------------------------------------------------"
echo "服务状态     : vpn-ss=${SS_STATUS}  vpn-subscription=${SUB_STATUS}"
echo "======================================================"
echo
