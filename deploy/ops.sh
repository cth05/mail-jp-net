#!/usr/bin/env bash
# ops.sh: lệnh vận hành mail-jp.net trên VPS (chạy bằng root).
#   ./ops.sh deploy            cập nhật code từ git và build lại app (Caddy vẫn chạy)
#   ./ops.sh deploy-all        như deploy nhưng tạo lại cả Caddy (sau khi sửa Caddyfile/compose)
#   ./ops.sh status            trạng thái container, tài nguyên
#   ./ops.sh health            gọi /healthz
#   ./ops.sh logs [app|caddy] [số dòng]
#   ./ops.sh restart [app|caddy|all]
#   ./ops.sh backup            sao lưu DB vào /root/backups (giữ 14 bản gần nhất)
set -euo pipefail

DEPLOY_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO="$(dirname "$DEPLOY_DIR")"
BACKUP_DIR="${BACKUP_DIR:-/root/backups}"
KEEP="${KEEP:-14}"
cd "$DEPLOY_DIR"

ACTION="${1:-help}"
ARG1="${2:-}"
ARG2="${3:-}"

service() {
  case "${1:-app}" in app|caddy) echo "${1:-app}" ;; *) echo "service không hợp lệ: $1" >&2; exit 2 ;; esac
}

wait_healthy() {
  # Hỏi thẳng app mỗi giây (lệnh healthcheck trong container gọi /healthz), không đợi
  # Docker: Docker chỉ chạy healthcheck 30 giây một lần nên lần đầu báo healthy muộn.
  for _ in $(seq 1 60); do
    if docker compose exec -T app mailjp healthcheck >/dev/null 2>&1; then
      echo "app healthy"
      return 0
    fi
    sleep 1
  done
  echo "app KHÔNG healthy sau 60 giây" >&2
  docker compose logs --tail 80 app >&2
  return 1
}

main() {
case "$ACTION" in
  deploy)
    git -C "$REPO" pull --ff-only
    echo "Code ở commit: $(git -C "$REPO" log --oneline -1)"
    mkdir -p data && chown 65532:65532 data
    docker compose up -d --build app
    docker image prune -f >/dev/null
    wait_healthy
    echo "Deploy xong sau ${SECONDS} giây"
    ;;
  deploy-all)
    git -C "$REPO" pull --ff-only
    mkdir -p data && chown 65532:65532 data
    docker compose up -d --build
    docker image prune -f >/dev/null
    wait_healthy
    docker compose ps
    echo "Deploy xong sau ${SECONDS} giây"
    ;;
  status)
    docker compose ps
    echo; echo "== Commit"; git -C "$REPO" log --oneline -3
    echo; echo "== VPS"; uptime; free -m; df -h / | tail -1
    echo; echo "== Dung lượng DB"; du -sh data 2>/dev/null || true
    echo; echo "== Container"; docker stats --no-stream --format 'table {{.Name}}\t{{.CPUPerc}}\t{{.MemUsage}}'
    ;;
  health)
    docker compose exec -T app mailjp healthcheck && echo "app: ok"
    site=$(grep -E '^SITE_URL=' .env 2>/dev/null | cut -d= -f2- || true)
    [ -n "$site" ] && curl -fsS --max-time 5 "$site/healthz" && echo
    ;;
  logs)
    svc=$(service "$ARG1")
    n="${ARG2:-200}"
    [[ "$n" =~ ^[0-9]{1,5}$ ]] || { echo "số dòng không hợp lệ" >&2; exit 2; }
    docker compose logs --no-color --tail "$n" "$svc"
    ;;
  restart)
    if [ "${ARG1:-app}" = all ]; then docker compose restart
    else docker compose restart "$(service "$ARG1")"; fi
    docker compose ps
    ;;
  backup)
    # Bản sao nhất quán của SQLite (thư 7 ngày gần nhất, thống kê, cài đặt).
    mkdir -p "$BACKUP_DIR" && chmod 700 "$BACKUP_DIR"
    name="backup-$(date +%Y%m%d-%H%M%S).db"
    docker compose exec -T app mailjp backup "/data/$name"
    gzip -c "data/$name" > "$BACKUP_DIR/mailjp-$name.gz" && rm -f "data/$name"
    ls -1t "$BACKUP_DIR"/mailjp-*.gz | tail -n +"$((KEEP + 1))" | xargs -r rm -f
    ls -lh "$BACKUP_DIR" | tail -5
    ;;
  help|*)
    sed -n '2,9p' "$DEPLOY_DIR/ops.sh" | sed 's/^# \{0,1\}//'
    [ "$ACTION" = help ] || exit 2
    ;;
esac
}

main
