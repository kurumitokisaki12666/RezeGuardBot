<div align="center">
<img src="assets/icon.svg" width="96" alt="RezeGuardBot icon">

# RezeGuardBot

**面向 Telegram 群组的 Go 群管与反垃圾机器人**

[![License: GPL-3.0](https://img.shields.io/badge/License-GPL--3.0-blue.svg)](LICENSE) ![Go](https://img.shields.io/badge/Go-1.27.4-00ADD8) [![Release](https://img.shields.io/github/v/release/kurumitokisaki12666/RezeGuardBot)](https://github.com/kurumitokisaki12666/RezeGuardBot/releases)
</div>

RezeGuardBot 是一个用 Go 编写、基于 [telego](https://github.com/mymmrac/telego) 的 Telegram 群组管理与反垃圾机器人。项目名 **Reze** 取自《电锯人》的蕾塞：平时像温柔亲切的邻家姐姐一样迎接新人、递上控制台；遇到广告号、爆群脚本与引流陷阱时，就会立刻拉响引线利落拆掉。误伤时她也会诚恳道歉、留足申诉与一键撤销台阶。

覆盖多源黑名单融合、六字符彩色动态图九宫格验证、双窗口 Anti-Raid 防爆群、中文反混淆广告拦截、纯 Go 图片二维码/感知哈希识别（含可选外部 VLM OCR）、编辑消息复检、资料层防护、跨群联邦封禁闭环与值班数据统计。

本项目继续沿用 MySQL 8 + Redis + Docker Compose 架构增量演进，兼容存量群配置、审计表与历史处罚数据。

## 核心功能

### 1. 多源黑名单融合（Phase 1）

- **CAS Fail-Open 与熔断**：按 `cas.chat/api` 规范通过 `Authorization: Bearer <key>` 鉴权，单次超时 `1.5s`，连续失败 `5` 次触发 `60s` 熔断并返回 `UNKNOWN` 降级放行进入验证，绝不卡死真人。
- **LOLS 本地快照（免密钥）**：后台拉取并持久化全量/每小时增量 `banlist` 与 `scammers` 快照，采用排序 `[]int64` 二分查找与 O(N+M) 增量合并（避免全量 ID 占用 Redis 内存）；下载失败保留上一份有效快照。
- **GKY 可选源**：默认关闭，内置 `≤3 req/s` 限流与 Fail-Open 兜底。
- **白名单优先与分档决策**：白名单/申诉豁免（优先级 0）压倒一切黑名单；本地生效中的 `globalban`、CAS 确诊、LOLS `scammers` 或 ≥2 源命中判高置信直接拦截；单源 LOLS `banlist` 或 GKY 命中判中置信（升级为严苛动态九宫格或仅记审计）。
- **误杀申诉闭环**：撤销或申诉通过自动写入 `blacklist_whitelist` 并清除 Redis 阳性缓存。

### 2. 统一动态图验证（Phase 2）

新成员入群与门外审批统一收口为唯一验证方式——**「六字符彩色动态 GIF + 3×3 九宫格整串选项」**（已移除旧算术/表情/关注频道/私聊按钮/高防静态图/混合随机模式）：

- **动态防截图**：纯 Go 生成 6 字符彩色多帧动态 GIF（位移、噪点、干扰线、时序遮挡），预生成验证码池（默认池深 `100`）避免爆群打满 CPU。
- **选项防猜与防抢点**：9 选项两两汉明距离 ≥ 2 并打散首尾字符；`callback_data` 为 17 字节随机令牌，先 Peek 校验本人身份再原子消费防重放；默认防抢点 `600ms`（严苛档 `1000ms`）、最多 `2` 次尝试（可配 `1–3` 次），答错立即换图换选项。
- **24h 持久化验证预算**：单用户单群 24h 内累计失败达上限（默认 `6` 次）后踢出并冷却 24 小时，重启不失效。
- **出题位置与兜底**：支持群内出题（默认超时 `120s`）或私聊跳转出题（默认超时 `180s`）；保留「👮 管理员直接通过」与「🛡️ 申诉」入口。
- **手动复核 `/reverify`**：对可疑潜伏广告号发起 24 小时二次验证，期间禁言、超时自动移出。

### 3. Anti-Raid 双窗口防爆群（Phase 3）

- **突发滑动窗口（Redis ZSET）**：按群规模分档（小群 5 人/60s、中群 10 人/60s、大群 20 人/60s），面板可覆盖 `5–50`。
- **慢滴渗透检测**：默认 `50 人 / 1h` 且验证失败/超时率 `>= 60%` 触发。
- **应急态与限速队列**：默认温和动作 `restrict`（静音+严苛验证+私聊跳转），可选 `kick` / `temp_ban 1h`；自动恢复 `30m`（滑动续期上限 `6h`，冷却 `10m`）；管理员告警 45s 聚合编辑同一消息不刷屏；群级限速优先级队列对抗 Telegram `20 msg/min` 上限。
- **事后批量清理与一键撤销**：先生成 Dry-Run 预览（总数 + 抽样 15 人），自动豁免管理员、白名单及通过验证且有正常发言的老成员，支持按 `batch_id` 跨重启一键撤销。

### 4. 反广告、编辑复检与图片识别（Phase 4–5）

- **中文黑灰产反混淆引擎**：零宽字符/穿插标点剥离、繁简与形近字折叠、谐音与偏旁拆字还原、结构化收益承诺句式识别，内置高危广告词库 60+ 条。
- **低误杀外链策略**：普通官网、文档、博客与常规 `t.me/<用户名>` 分享默认放行；精准拦截拉人邀请链、短链跳转、裸 IP、高危垃圾后缀及夹带引流/返利意图的外链。
- **纯 Go 图片广告识别**（`internal/imgscan`）：
  - **规则版本化缓存**（`file_unique_id` Redis 缓存）。
  - **全员零成本本地检查**：五区域补扫 QR 解码（`gozxing`）+ 64 位感知哈希 pHash（`goimagehash`，汉明距离 `<= 5` 命中、`6–10` 仅审计；老成员单独 pHash 命中仅删消息记日志不自动封禁）。
  - **可选外部 VLM OCR**（默认**关闭**，非内置强制 AI 审核）：支持 OpenAI 兼容 Vision API（如 `qwen-vl-ocr` / `gemini-3.1-flash-lite`），缩图至长边 `<= 768px`、低信任/新人门控与单群每日配额（默认 `100`），超限/超时 Fail-Open；无容器内重型 OCR 模型。
  - 误杀撤销或申诉通过自动删除 `spam_image_hash` 并失效 Redis 缓存（跨重启有效）。
- **编辑消息全链路复检**：移除编辑消息跳过矩阵重复与重复联系方式检测的盲区（带去重键防重复计数）；编辑替换图片/说明文字同步触发 `imgscan` 与 `ad_detect`。
- **入群资料层防护**：普通入群与门外审批双入口检查昵称、用户名、Bio（5 分钟 Redis 缓存）与可选头像（默认关闭，仅零成本 QR + pHash，失败静默跳过）；默认动作 `strict_captcha`，撤销或申诉通过自动豁免 30 天。

### 5. 跨群联邦与数据统计（Phase 6）

- **跨群联邦 GlobalBan 闭环**：默认**关闭**；仅在管理员显式绑定同一 `federation_id` 并开启 `sync_ban` / `sync_unban` 的群之间同步封禁与撤销；未绑定群与其他联邦群不受影响，已撤销记录不再拦截。
- **数据统计看板**：私聊面板「📊 数据统计」支持 `24h / 7d / 30d` 切换，展示入群总数、动态验证通过率/超时率/抢点拦截数、分引擎拦截分布及申诉率/一键撤销率（误杀代理指标）。

### 6. 群管理、举报申诉与私聊面板

- 完整执法命令：`/mute`、`/ban`、`/tempban`、`/unmute`、`/unban`、`/kick`、`/warn`、`/unwarn`、`/warns`、`/lockall`、`/unlockall`、`/slowmode`、`/nightmode`、`/purge`、`/cleanup`、`/files`、`/bansticker`、`/reverify`（别名 `/verify`）、`/governance`、`/rule`、`/community`、`/rules`、`/notes`、`/zombies`、`/trust`、`/untrust`、`/dryrun`、`/exportcfg`、`/copycfg`、`/reportmode`、`/report`、`/info`、`/me`。
- 私聊 `/setbot` 直达可视化管理面板，涵盖验证、黑名单融合、Anti-Raid、图片识别、资料防护、跨群联邦、数据统计、待办中心、规则试跑与权限自检。

## 部署

### 环境要求与构建

需要 Go `1.27.4` 或兼容版本（推荐开启 CGO 以支持 `-race` 测试，生产镜像静态编译 `CGO_ENABLED=0` 并以非 root `65532:65532` 运行）：

```bash
go test ./... -race
go build ./cmd/rezeguardbot
./rezeguardbot -version
```

Docker Compose 部署支持 `scripts/upgrade.sh` 升级脚本（按 digest 固定镜像、自动备份、`-check` 预检、仅重建 Bot 服务）。

### 主要环境变量

| 变量 | 说明 | 默认值 |
| --- | --- | --- |
| `REZE_CONFIG` | 配置文件路径（默认 `config.json`） | `config.json` |
| `REZE_MYSQL_DSN` | MySQL 连接串（或沿用 `SPRING_DATASOURCE_*`） | — |
| `REZE_REDIS_URL` | Redis 连接地址 | `redis:6379` |
| `REZE_WEBHOOK_SECRET` | Webhook 密钥（可选） | — |
| `REZE_CAS_API_KEY` | CAS 反垃圾 API Key（使用 `Authorization: Bearer`） | 空（不启用 CAS） |
| `REZE_LOLS_ENABLED` | 是否启用免密钥 LOLS 本地快照 | `true` |
| `REZE_LOLS_DATA_DIR` | LOLS 快照落盘目录 | `/app/data/lols` |
| `REZE_GKY_ENABLED` | 是否启用 GKY 可选源 | `false` |
| `REZE_GKY_URL` | GKY 端点覆盖（可选） | — |
| `REZE_VLM_API_URL` | 可选 OpenAI 兼容 Vision API 地址 | 空（关闭 VLM） |
| `REZE_VLM_API_KEY` | 可选 Vision API Key | 空 |
| `REZE_VLM_MODEL` | 可选 Vision 模型名 | 空 |
| `REZE_VLM_DAILY_QUOTA` | 全局每日 VLM 调用上限 | — |

### 升级与回滚说明

- 升级前务必执行 `mysqldump --single-transaction --routines --triggers` 全库备份并校验非空，同时备份 `.env` 与 `docker-compose.yml`。
- `group_advanced_guard.hybrid_modes` 列自 `v0.3.2` 起已废弃（不再读写新模式），为保持向后兼容回滚在 `v0.3.7` 中**未执行 `DROP`**。
- 若需从 `v0.3.2+` 回退到 `<= v0.3.1` 旧镜像，旧代码不认识 `'dynamic_grid'`，请**先**用备份表 `reze_migration_backup_v032` 还原 `groupinfo.captchaMode` 再启动旧镜像：
  ```sql
  UPDATE groupinfo g
  JOIN reze_migration_backup_v032 b ON b.group_id COLLATE utf8mb4_bin = g.groupId COLLATE utf8mb4_bin
  SET g.captchaMode = b.old_captcha_mode;
  ```

## 更新日志

详见 [CHANGELOG.md](CHANGELOG.md) 与 [Releases](https://github.com/kurumitokisaki12666/RezeGuardBot/releases)。

## 许可证

GPL-3.0，见 [LICENSE](LICENSE)。
