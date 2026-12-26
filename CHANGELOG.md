# Changelog

## 0.4.0

### Changed
- **动态图九宫格选项升级为偶校验前缀/后缀结构**（`internal/captcha/options.go`）：每个位置选取 2 个不形近的候选字形，前 3 位与后 3 位分别按偶校验图案生成 3 种半串，9 个选项构成 `3 前缀 × 3 后缀` 笛卡尔积；每种前缀与后缀恰好出现 3 次、任意两项汉明距离 `>= 2`，打散排列且同一行/列不会出现完整前缀组或后缀组。保留 6 帧时序遮挡生成器、token、600ms 防抢点、2 次机会、24h 预算与答错换图逻辑不变。
- **回调提示全面改为顶部小提示（Toast）**：`dynamic_captcha.go`、`preview.go`、`panel.go`、`service.go` 中所有 `AnswerCallbackQuery` 默认改为 `ShowAlert: false`；仅「非本人点击」验证按钮保留 `ShowAlert: true` 模态弹窗拦截。
- **防抢点文案调整**：`dynamic_captcha.go` 与 `preview.go` 中 `<600ms` / `<%dms` 改为 `%dms 内` / `600ms 内`。

### Fixed
- **面板「🖼️ 图片排雷」点击无响应（Telegram HTTP 400）**：`internal/bot/panel.go` 图片排雷页原含未转义 `入群 <7d`，HTML 解析模式下 `<7d` 被误判为标签导致编辑失败且静默无反馈；现改写为 `入群不足 7 天`，并补充全仓 `ModeHTML` 审计与测试校验。
- **Anti-Raid Dry-Run 预览 HTML 转义**：`internal/antiraid/cleanup.go` 对 `batchID`、动作名称、`FirstName`、`VerifyState` 补齐 `html.EscapeString`。
- **面板编辑与渲染失败兜底**：`internal/bot/panel.go` 在渲染或编辑失败时记录日志并回调小提示「蕾塞这边卡了一下，再点一次试试」，不再静默无反馈。

### Migration
- 无数据库结构变更，无新增环境变量；可与 `v0.3.9` 直接双向切换回滚。

## 0.3.9

### Added
- **数字变体归一化**（`internal/bot/ad_detect.go`）：新增 `normalizeNumericVariants` 并在 `foldAdObfuscation` 中调用：
  - 数字上下文内将字母 `o`/`O` 还原为 `0`（如 `60OOO` → `60000`、`600 OOO` → `600000`、`6O OOOO` → `600000`、`600,OOO` → `600000`）。
  - 去除数字之间的空格、`tab`、`,`、`、`、`，`、`.`、`。` 并拼接（如 `600 000` → `600000`）。
  - 严格限定数字上下文，普通英文单词（如 `hello`、`good`、`200 ok`）与单独 `OOO` 不受影响。
- **纯链接违规不封禁策略**（`internal/bot/link_policy.go`、`internal/storage/advanced.go`）：
  - 纯链接命中（仅命中 `🔗 风险/拉人链` 或 `🔗 禁外链`，未命中反混淆广告文案/矩阵重复/黑名单）一律只删消息 + 记独立「链接提醒」计数，**永远不封禁、不踢出、不计入通往封禁的警告阶梯**，处置上限封顶禁言。
  - **链接 + 广告文案 / 矩阵重复**：照旧走完整处罚阶梯，该封就封。
  - **批量高危链升级**：单条高危链（`t.me/+`、`t.me/addlist/`、`t.me/proxy`、`t.me/socks`、短链/裸 IP）仍属纯链接档；同一账号 10 分钟内累计发送达到阈值（默认 `5` 条，面板可配 `3 / 5 / 8 / 10`）则自动升级走完整处罚阶梯。
  - 面板新增「🔗 链接处置」三档：`删+提醒`（默认）/ `删+禁言 10 分钟` / `删+禁言 1 小时`，每群独立并支持 `/copycfg` 复制。
  - 统计页「风险外链」拦截数照常统计（同时覆盖 `GO_LINK_DELETE` 与 `GO_LOCK_LINK`）；纯链接删提醒不污染封禁警告阶梯与误杀/申诉指标。
- 新增测试：`TestNumericVariantNormalizationAndIncomeClaim` 与 `TestPureLinkNoBanAndBatchEscalation`。

### Changed
- 未改动其他反混淆/黑名单/验证/防爆群判定逻辑与阈值。
- 延续蕾塞文案风格（纯链接提醒与升级提示统一 `💣` 前缀，禁言档附申诉入口）。

### Removed
- 无。

### Migration
- 幂等新增表：`group_link_warns`（独立链接提醒计数）。
- 幂等新增列：`group_advanced_guard.link_action`（`VARCHAR(16) NOT NULL DEFAULT 'delete'`，旧群默认「删+提醒」）、`group_advanced_guard.link_batch_limit`（`INT NOT NULL DEFAULT 5`）。无破坏性变更。
- **回滚提示**：已因纯链接被封的存量处罚不自动回溯（管理员可一键撤销）；从 `v0.3.9` 回退至 `v0.3.8`/`v0.3.7` 可直接替换镜像。

### Fixed
- 修复广告用字母 `o`/`O` 冒充 `0`、用空格/标点拆数字导致 `adIncomeClaimRe` 无法匹配完整金额的问题。
- 修复正常群友分享外链被误计入通往封禁的通用警告阶梯的问题。

## 0.3.8

### Added
- 无（纯文案统一版本）。

### Changed
- **全仓用户可见文案统一为「蕾塞」人设风格（纯文案调整，无业务逻辑、判定阈值、回调数据、命令名或表结构变更）**：
  - 温柔亲切日常/欢迎/帮助 + 短冷带压迫感执法/拦截 + 诚恳给台阶的误杀申诉/撤销。
  - 执法与系统通知统一 `💣` 前缀；面板页面保留各自功能图标并统一标题风格（黑名单防线 / 防爆群警戒 / 图片排雷 / 资料安检 / 值班账本）。
  - 术语统一：全仓「严苛验证 / 严格验证」统一为「**加严验证**」并在黑名单防线页注明含义（2 次机会 · 1000ms 防抢点）；统一使用「验证 / 复核 / 申诉 / 撤销」。
  - 涵盖文件：`internal/bot/antiraid.go`、`internal/antiraid/cleanup.go`、`internal/bot/dynamic_captcha.go`、`internal/bot/imgscan.go`、`internal/bot/profile_guard.go`、`internal/bot/entry.go`、`internal/bot/high.go`、`internal/bot/service.go`、`internal/bot/sanctions.go`、`internal/bot/verification_release.go`、`internal/bot/stats.go`、`internal/bot/panel.go`、`internal/bot/preview.go`。
- `README.md` 开头补充两三句蕾塞人设介绍，功能列表保持专业准确。

### Removed
- 无。

### Migration
- 无数据库迁移或新增环境变量。

### Fixed
- 无。

## 0.3.7

### Added
- 新增 `storage.MySQL.CasesBySourcePrefix`，支持 `Anti-Raid` 批量清理在容器重启后仍可按 `batch_id` 一键撤销。
- 新增 `imgscan.SaveCaseUniqueID` / `PopCaseUniqueID`（Redis 持久化 `case_id → file_unique_id`，TTL 30 天），确保图片误杀撤销在容器重启后仍可清除阳性缓存。
- 回归测试覆盖：LOLS 未加载 `banlist` 返回 `UNKNOWN`、`MergeSortedIDs` 线性合并与无增量零拷贝、`imgscan` 案件映射持久化/消费。

### Changed
- **LOLS 全量下载上限上调至 `256 MiB`**（2026-12-26 实测 `banlist.json` 已达 `125,254,877` 字节 / `11,399,194` ID，`banlist-1h.json` `3,670` 字节 / `334` ID，`scammers.json` `2,792,060` 字节 / `12,446` ID，原 `128 MiB` 上限已使用 93.3%）。
- **`MergeSortedIDs` 改为 O(N+M) 双指针合并 + 无增量零拷贝跳过**，显著降低 11.4M 条快照在 `512m` 内存限制下的每小时增量更新峰值开销。
- 更新 `README.md` 与 GitHub 仓库简介，移除已废弃的旧验证模式描述，明确外部 VLM OCR 为默认关闭的可选能力；更新 `/help` 面板文案，移除「混合随机 / 混合验证」残留字样。
- `group_advanced_guard.hybrid_modes` 列与 `AdvancedGuard.HybridModes` 字段标注为 **DEPRECATED**（自 `v0.3.2` 起已不再用于业务判定），本版不执行 `DROP` 以保障向后兼容回滚。
- 清理 `internal/bot/service_test.go` 测试夹具中的 `@kurumi` 字样，统一替换为中性用户名 `@alice`。

### Removed
- 无破坏性表/列删除。

### Migration
- 无新增表或列变更；与 `v0.3.6` 数据库结构完全兼容。
- **回滚提示**：从 `v0.3.7` 回退到 `v0.3.6`–`v0.3.2` 可直接替换镜像；若回退到 `<= v0.3.1`，仍须**先**从 `reze_migration_backup_v032` 还原 `groupinfo.captchaMode` 再启动旧镜像。

### Fixed
- **修复跨群联邦 `globalban` 越权连坐、已撤销记录继续拦截及 MySQL 8.4 排序规则冲突（Error 1267）缺陷**：`ScreenEntry` 与 `Profile` 统一改为 `isGlobalBannedForGroup`，显式使用 `COLLATE utf8mb4_bin` 避免旧 `utf8mb4_general_ci` `globalban` 与新 `utf8mb4_0900_ai_ci` `group_federation` 联表报错；严格过滤 `status='active'`，且仅对显式绑定同一 `federation_id` 并开启 `sync_ban` 的群生效（旧版空 `federation_id` 记录保持向后兼容）。
- **修复普通入群路径 `Service.join` 未传入 `localGlobalBan` 的缺陷**：接入 `ScreenEntry` 返回的联邦作用域封禁状态，使同联邦群在普通入群时也能自动拦截。
- **修复 LOLS `scammers` 已加载而 `banlist` 尚未加载时误判 `LevelClean` 的缺陷**：改为返回 `LevelUnknown`（已命中 `scammers` 仍立即判高置信拦截）。
- **修复图片识别 Redis 阳性缓存命中时一律不封禁（`allowBan=false`）的缺陷**：缓存命中的 `qr` / `vlm` 广告与非老成员 `phash` 命中现按统一规则执行处置；同时修复 `imgUndoUniqueID` 仅存内存导致重启后撤销无法清缓存与内存无界增长的问题。
- **修复 Anti-Raid 慢滴检测与 Dry-Run 豁免链路断线问题**：验证失败/超时时分别更新 `raid_join_log` 为 `failed` / `timeout`，正常消息过检后调用 `IncJoinLogMessage` 累加发言计数；批次撤销改为支持数据库 `reze_case` 前缀回溯。
- **修复申诉通过路径遗漏 `profile:` 30 天白名单豁免的问题**，与管理员一键撤销行为对齐。
- **加固门外审批 `entryAnswer`**：先 `PeekGridToken` 校验本人与 `VerifyID` 后再原子消费，防止跨用户误消耗令牌。

## 0.3.6

### Added
- **跨群封禁同步（GlobalBan 闭环）**：
  - 支持管理员显式绑定同一 `federation_id` 并独立开关 `sync_ban` / `sync_unban`（默认**关闭**，绝不强行跨无关群连坐）。
  - 源群封禁时写入 `globalban`（`status='active'`）并向同联邦其他授权群广播封禁；任一授权群一键撤销或申诉通过时标记 `globalban.status='revoked'` 并广播解封。
- **拦截统计与误杀代理指标视图**（`internal/bot/stats.go`、`internal/storage/stats.go`）：
  - 私聊管理面板新增「📊 数据统计」页，支持 `24h / 7d / 30d` 切换，展示入群总数、动态验证通过率/超时率/抢点拦截数、分引擎拦截分布（反混淆/外链/黑名单/Raid/图片/资料层），以及申诉率与一键撤销率（误杀代理指标）。
  - 私聊管理面板新增「🌐 跨群联邦」设置页与 `fedid` 输入向导。

### Changed
- 入群、验证通过/超时/抢点、黑名单/Raid/图片/资料层/反混淆/外链拦截、申诉与撤销全链路写入按日预聚合表 `group_daily_stats`。

### Removed
- 无。

### Migration
- 新增表：`group_federation`、`group_daily_stats`（按日预聚合，避免实时 `COUNT(*)` 拖慢面板；历史数据不强行全表回填，自 `v0.3.6` 上线日起向前累计）。
- 扩展 `globalban` 新增列：`source_group_id`、`federation_id`、`operator_id`、`status`、`updated_at`。无破坏性变更。

### Fixed
- 无。

## 0.3.5

### Added
- 新增资料层防护模块 `internal/bot/profile_guard.go` 与存储 `internal/storage/profile_guard.go`：
  - 在**普通入群**与**门外审批**双入口统一检查：昵称（First/Last Name）、用户名（Username）、Bio（复用 5 分钟 Redis 缓存前移至入群触发）与可选头像（零成本 QR + pHash，失败静默跳过不处罚）。
  - 昵称/用户名/Bio 全部送入中文反混淆引擎 `detectTextAd`；默认动作 `strict_captcha` 降低误伤，撤销处罚时自动写入 30 天本群资料白名单。
- 私聊管理面板新增「🪪 资料防护」设置页。

### Changed
- **编辑消息全链路复检补齐**：移除 `content.go` 矩阵重复检测与 `advanced.go` 重复联系方式检测中的 `!edited` 盲区，并新增 `reze:go:matrixseen:<group>:<msgID>:<hash>` 去重键防止同一编辑重复计数。

### Removed
- 无。

### Migration
- 新增表：`group_profile_guard`（默认开启昵称/用户名/Bio、关闭头像、动作 `strict_captcha`）。无破坏性变更。

### Fixed
- 修复新号先发正常消息（如"你好"）再编辑为广告/矩阵重复文案/图片即可绕过检测的盲区。

## 0.3.4

### Added
- 新增纯 Go 图片广告识别包 `internal/imgscan`（`cache.go`、`qr.go`、`phash.go`、`vlm.go`、`worker.go`）与 Bot 集成 `internal/bot/imgscan.go`：
  - **规则版本号缓存**：按 `reze:imgscan:<ruleVer>:<file_unique_id>` 缓存，升级规则版本旧缓存自动失效。
  - **纯 Go 二维码解码**（`github.com/makiuchi-d/gozxing v0.1.1`，MIT License）：全图 + 五区域裁剪补扫多码海报；结果回灌中文反混淆引擎与外链策略。
  - **64 位感知哈希 pHash**（`github.com/corona10/goimagehash v1.1.0`，BSD-2-Clause License）：汉明距离 `<= 5` 命中、`6–10` 仅作嫌疑审计；老成员（入群 ≥7 天）单独命中仅删消息记日志不自动封禁；算法版本 `phash-v1` 一并存库。
  - **可选 OpenAI 兼容 Vision OCR**：缩图至长边 `<= 768px` 再调用，按低信任/新人门控 + 单群每日配额（默认 `100`）+ 全局每日上限，超限/超时 Fail-Open 并继续执行零成本本地检查。
  - **2–4 并发异步池**（默认 `3` 并发），不阻塞更新轮询。
- **全员零成本覆盖**：缓存、QR、pHash 对所有非管理员/非白名单成员执行，防止潜伏老号发二维码广告。
- 新增环境变量：`REZE_VLM_API_URL`、`REZE_VLM_API_KEY`、`REZE_VLM_MODEL`、`REZE_VLM_DAILY_QUOTA`。
- 私聊管理面板新增「🖼️ 图片识别」设置页。

### Changed
- 消息与编辑消息中的 Photo / Document-Image 自动接入异步图片扫描；撤销或申诉通过 `img:*` 处罚时自动删除 `spam_image_hash` 记录并失效 Redis 阳性缓存。

### Removed
- 无。

### Migration
- 新增表：`group_imgscan_config`（默认 QR/pHash 开启、VLM 关闭）、`spam_image_hash`。无破坏性变更。

### Fixed
- 无。

## 0.3.3

### Added
- 新增双窗口 Anti-Raid 防爆群包 `internal/antiraid`（`detector.go`、`controller.go`、`cleanup.go`）与 Bot 集成 `internal/bot/antiraid.go`：
  - **突发滑动窗口（Redis ZSET）**：按群规模自动分档（小群 5 人/60s、中群 10 人/60s、大群 20 人/60s），面板可手动覆盖 `5–50`。
  - **慢滴渗透检测**：默认 `50 人 / 1h` 且近 1h 验证失败/超时率 `>= 60%` 触发。
  - **应急态状态机**：默认温和动作 `restrict`（静音+严苛验证+私聊跳转），可选 `kick` / `temp_ban 1h`；自动恢复 `30m`（滑动续期上限 `6h`，冷却 `10m`）；管理员告警 45s 聚合编辑同一消息不刷屏。
  - **群级限速优先级队列**：对抗 Telegram 单群 `20 msg/min` 上限（封禁/清理优先于发新验证卡），超速自动切静音私聊跳转触发。
  - **事后批量清理与一键撤销**：先生成 Dry-Run 预览（总数 + 抽样 15 人），自动豁免管理员、白名单及通过验证且有正常发言的老成员，支持按 `batch_id` 一键批量撤销。
- 私聊管理面板新增「🚨 Anti-Raid 防爆」页面。

### Changed
- `Service.join` 接入突发/慢滴检测、应急态处置与群级限速降级；`raid_join_log` 按 7 天保留策略滚动记录入群/验证/发言状态。

### Removed
- 无。

### Migration
- 新增表：`group_antiraid_config`（兼容读取旧 `groupinfo.antiRaidFlag` / `antiRaidSetting`）、`raid_join_log`。
- 扩展 `raid_incident` 新增列：`trigger_type`、`affected_count`、`cleanup_batch_id`、`started_at`。无破坏性变更。

### Fixed
- 修复爆群并发发验证卡易触发 Telegram 429 拖垮群管动作的隐患。

## 0.3.2

### Added
- 新增纯 Go 动态验证码包 `internal/captcha`（`generator.go`、`options.go`、`token.go`、`pool.go`）：
  - **6 字符彩色多帧动态 GIF**（240×90，6 帧时序遮挡 + 位移 + 彩色噪点/干扰线，单帧截图无法读全 6 位字符，零外部 TTF/CGO 依赖）。
  - **3×3 九宫格整串选项**（1 正确 + 8 干扰，强制两两汉明距离 ≥ 2、打散相同首尾字符、随机洗牌）。
  - **17 字节不透明 `callback_data`**（`v:<nonce8>:<opt6>`），Redis 存储 `{chat_id, user_id, verify_id, is_correct}`，TTL=超时+30s，先 Peek 校验本人身份再原子 `GET+DEL` 消费防重放。
  - **预生成验证码池**（默认池深 `100`，后台异步补充；池空时降级限流现场生成，统计池水位与耗时）。
- 新增防抢点（默认 `600ms`，严苛档固定 `1000ms`）、默认最多 `2` 次尝试（可配 `1–3` 次）、答错立即换图换选项、以及**单用户单群 24h 持久化验证预算**（默认累计失败 `6` 次移出并冷却 24 小时，重启不失效）。
- Phase 1 黑名单中置信命中自动升级为**严苛动态九宫格**（2 次机会 + 1000ms 防抢点）。

### Changed
- 所有入群验证（普通入群、私聊跳转出题、门外审批、`chat_join_request` 与 `/reverify`）统一收口为「六字符彩色动态图 + 3×3 九宫格」。
- 群内默认超时 `120s`，私聊跳转默认超时 `180s`；保留「管理员直接通过（`rva:`）」与「申诉入口」。
- 管理面板验证页移除模式选择，仅保留开关、出题位置（群内/私聊跳转）、超时秒数、最大尝试次数、防抢点毫秒数、门外审批开关。

### Removed
- 彻底移除算术（`compute`）、表情（`emoji`）、关注频道（`joinChannel`）、私聊按钮（`privateButton`）、高防静态图（`highDefense`）、混合随机（`hybrid`）及其实现文件 `internal/bot/keypad.go` 与混合池配置 UI。

### Migration
- 新增表：`group_captcha_config`、`verify_budget`、`reze_migration_backup_v032`；`reze_verify` 新增列 `sent_at_ms`、`attempts`、`max_attempts`、`min_click_ms`、`delivery_mode`。
- 一次性幂等迁移 `migrate-v032-dynamic-grid`：先将 `groupinfo.captchaMode` 原值备份至 `reze_migration_backup_v032`，再统一更新为 `'dynamic_grid'`（保留 `intoGroupCheckFlag` 与 `verify_in_dm` 原值）。
- 启动时自动扫描 `reze_verify` 中旧模式待验证记录，删除旧卡片、标记 `'migrated_cancelled'` 并向仍在群内成员重发动态九宫格新卡。
- **回滚提示**：若需回退至 `<= v0.3.1` 旧镜像，旧代码不认识 `'dynamic_grid'`，请**先**用 `reze_migration_backup_v032` 还原 `groupinfo.captchaMode`，**再**启动旧镜像。

### Fixed
- 修复非本人点击验证按钮可能误消耗/破坏目标用户验证状态的问题（先 Peek 校验 `From.ID` 再原子消费）。

## 0.3.1

### Added
- 新增多源黑名单融合模块 `internal/blacklist`（`provider.go`、`cas.go`、`lols.go`、`gky.go`、`fusion.go`）：
  - **CAS 鉴权与熔断**：按 `cas.chat/api` 官方规范使用 `Authorization: Bearer <key>` 请求头；单次超时 `1.5s`，连续失败 `5` 次触发 `60s` 熔断并立即返回 `UNKNOWN`（Fail-Open）。
  - **LOLS 本地快照（免密钥）**：后台异步拉取并持久化 `banlist.json`（全量）、`banlist-1h.json`（每小时增量）、`scammers.json`（骗子库），采用排序 `[]int64` 二分查找（避免全量 ID 灌入 Redis 耗费内存）；失败保留上一份有效快照不清空；支持 `.txt` 回退解析。
  - **GKY 可选源**：默认关闭，内置 `≤3 req/s` 限流器与 Fail-Open 兜底。
  - **分档决策与白名单优先级**：白名单/申诉豁免（优先级 0）压倒所有黑名单；本地 `globalban`、CAS 确诊、LOLS `scammers` 或 ≥2 源命中判高置信直接拦截；单源 LOLS `banlist` 或 GKY 命中判中置信（面板可选 `strict_captcha` 严苛验证 / `log_only` 仅记审计）。
  - **Redis 缓存**：按源缓存阳性 `12h`、阴性 `15m`，错误/UNKNOWN 不缓存；申诉通过或一键撤销时自动写入 `blacklist_whitelist` 并清除阳性缓存。
- 新增环境变量：`REZE_LOLS_ENABLED`（默认 `true`）、`REZE_LOLS_DATA_DIR`、`REZE_GKY_ENABLED`（默认 `false`）、`REZE_GKY_URL`。
- 私聊群管面板新增「🧾 黑名单融合」设置页，支持单群独立开关 CAS / LOLS / GKY 与中置信处理动作。

### Changed
- 普通入群流程 `Service.join` 与门外入群审批 `Service.advanceEntry` 统一接入多源黑名单预检，总超时预算 `2.0s`。
- Phase 1 期间中置信命中暂路由至现有 `highDefense` 严苛验证（Phase 2 上线后自动切换为严苛动态九宫格）。

### Removed
- 移除旧版 `advanceEntry` 在 CAS 报错时持续停留在 `screen` 状态每 15s 重试并在 240s 后拒审真人的阻塞逻辑。

### Migration
- 幂等新增表：`group_blacklist_policy`（缺失记录时自动继承旧 `groupinfo.casCheckFlag`）、`blacklist_whitelist`。无破坏性变更。

### Fixed
- 修复未配置 `REZE_CAS_API_KEY` 或 CAS 返回 `401/429/5xx`/超时时误将真人卡死并拒绝入群的线上可用性缺陷。

## 0.3.0

- **放宽普通 `t.me/<机器人/频道/用户>` 链接分享，消除正常推荐 Bot / 帖子误删（与 `@username` 尺度对齐）**：
  - 「🔗 风险/拉人链」不再一刀切拦截所有非本群的 `t.me/<名称>` 链接——群友日常分享机器人（如 `https://t.me/kurumi00bot`）、公开频道帖子或用户链接在无广告引流文案时均默认放行；同时内联 Bot（`via_bot`）与跨群引用（`external_reply`）携带普通正常链接且无广告文案时也不再误封；
  - 继续严格拦截高危拉人/刷屏链接：外部群/频道私密邀请链（`t.me/+...`、`t.me/joinchat/...`）、批量加群文件夹链（`t.me/addlist/...`）、赞助广告代理链（`t.me/proxy...`、`t.me/socks...`）、站外短链/裸 IP/垃圾域名后缀，以及任何**夹带广告引流/返利文案**的 `t.me` 或网页链接（如需一刀切禁止一切链接仍可单独开启「🔒 内容锁 → 🔗 禁外链」）。

## 0.2.9

- **放行 Telegram 官方礼物典藏品（`t.me/nft/...`）、贴纸/表情包与本群消息引用链接**：
  - 修复开启「🔗 风险/拉人链」拦截时，群友分享 Telegram 官方典藏礼物（如 `t.me/nft/FinePen-38535`）、会员兑换码（`t.me/giftcode/...`）、贴纸包（`t.me/addstickers/...`）、表情包（`t.me/addemoji/...`）、主题/背景（`t.me/addtheme/...`、`t.me/bg/...`）、语言包（`t.me/setlanguage/...`）以及引用本群内部消息/助力链接（`t.me/c/<本群ID>/...`、`t.me/boost/...`）被误删并记警告的问题；
  - 外部群/频道拉人链（`t.me/+...`、`t.me/joinchat/...`）、文件夹批量加群链（`t.me/addlist/...`）、赞助代理链（`t.me/proxy...`）、其他群/频道/机器人链接（`t.me/<外部账号>`、`t.me/c/<其他群ID>/...`）以及夹带广告引流文案的链接继续严格拦截。

## 0.2.8

- **补全群管理员 `/` 快捷指令菜单注册**：在启动自动注册的 `BotCommandScopeAllChatAdministrators` 菜单顶部（紧跟 `/setbot`）补入 `/reverify`（手动要求成员二次验证，期间禁言、24h 未过自动踢出），并同步补齐 `/warns`、`/tempban`、`/zombies`，群管理员输入 `/` 即可直接在弹窗列表中点选。

## 0.2.7

- **系统级升级中文黑灰产反混淆防广告引擎**：
  - 新增多层反混淆归一化（`foldAdObfuscation`）：自动剥离零宽字符/组合删除线与穿插标点，扩展近百字繁简广告字折叠，还原形近字（如 `曰入/囸入/目入 → 日入`）、支付与灰产同音谐音（如 `吱富宝/支富宝/芝付宝/支f宝/zfb → 支付宝`、`薇信/威信/微芯/v信 → 微信`、`银行咔 → 银行卡`、`兼直/坚职 → 兼职`、`泡分/足包分 → 跑分`、`无压金/无鸭金`、`果聊`、`约泡`、`菠菜盘口/代理` 等）及偏旁拆字（`支亻寸宝`、`微亻言`、`氵先钅戋`、`兼耳只` 等）；
  - 新增结构化句式拦截：识别大写金融数字/汉字数字/单位变体收益承诺（如 `曰入.伍仟`、`日入3k+`、`一单150米`、`秒结捌佰`）配合低门槛诱导或联系方式，识别灰产工具/账号变现诱导（如 `有支付宝/微信/银行卡/闲鱼就能做`）及收租实名账号黑产，扩充内置高危广告词库至 60+ 条；
  - 新增单账号定时重复引流兜底：同一普通成员 30 分钟内重复发送 ≥3 次完全相同且含外部 `@username` 或外链的引流文本时自动触发防广告处罚并顺带清理前序重复消息。
- **大幅降低正常群聊误伤（「不再过严」）**：
  - 放宽「🌐 外语刷屏」阈值：日常俄语/西里尔/阿语短句聊天及 `@好友` 母语交流均正常放行，仅拦截附带外链/外链按钮/外部转发的外语推广，或多行引流海报/超长外语刷屏墙（≥160 字母）；
  - 拆分「显式主动引流词（`私聊我/加我/加微` 等）」与普通 `@好友` 提及：群友日常 `@人` 聊到 `优惠券`、`福利`、`提现`、`押金`、`兼职` 等普通生活词不再误触发禁言，同时对 `vx/wx/zfb` 施加词边界与邮箱前缀排除，避免误伤 `VXLAN`、`AVX2`、`git@github.com`、"炒菠菜"、"有手就行" 等正常讨论；
  - 「新人冷启动保护」临时删媒体不再计入警告阶梯。
- **优化群管理指令体验**：
  - 普通非管理员成员在群内误触/输入管理指令保持静默忽略（不再刷屏「需要当前群的相应管理员权限。」，且不会绕过后续反广告检测）；
  - 缺少对应子权限的管理员执行指令，或输入纯文本昵称未回复消息时，改为发送 15 秒自动清理的具体指引；同时支持通过 Telegram `@` 成员列表点选（`text_mention`）直接定位无用户名成员。

## 0.2.6

- **新增手动复核验证指令 `/reverify`（别名 `/verify`，支持回复消息或加用户 ID）**：
  - 管理员对可疑潜伏广告号执行 `/reverify` 后，目标成员立即被全量禁言（验证通过前无法发言），群内弹出 `@目标成员` 的私聊跳转验证按钮（仅本人有效，附「👮 管理员直接通过」）；
  - 即使本群未开启自动入群验证也可独立使用；成员点进私聊完成 6 选项高防图片验证后立即恢复正常并清理消息；
  - 若 **24 小时内** 未完成验证，Bot 自动将其移出群组（踢出不永封）并清理验证入口与群内播报。
- **修复 `telegram.org` 等官网链接误删**：`intentGuide` 移除裸词 `telegram`，且 `blockedLinks` 判定广告意图前先剔除 URL 本体并要求「引流词 + 利益词」同时命中，彻底避免 `https://macos.telegram.org/#fast` 等官网或 `@人+普通链接` 被误删。

## 0.2.5

- **删消息与处罚通知附带原消息内容**：
  - 管理员私聊收到的「🔔 处罚通知」和新增的「🗑️ 删消息通知」均会直接附带被删的 **原消息摘要**（非文本消息标注图片/视频/文件名等），无需盲猜是否误判；
- **补齐自动警告触发条件与 `X/N` 进度展示**：
  - 「⚖️ 广告处罚」新增 **「删+记警告」** 档位（`仅删消息 → 删+记警告 → 删+禁言1h → 删+封禁`）；
  - 「🔒 超强防广告 · 内容锁 · 夜间模式」面板新增 **「⚠️ 删消息自动警告」** 开关（`group_advanced_guard.auto_warn`，旧库自动补列并支持 `/copycfg`），开启后任何违规删消息都会自动累计警告；
  - 触发警告时，群内 15 秒清理提示与管理员私聊通知均明确标出 **`警告 X/3`**，满阈值自动执行禁言/封禁并清零警告计数。

## 0.2.4

- **消除点歌/GIF 等内联 Bot、跨群引用与 Story 分享误封**：`via_bot`（如 `@DeezerMusicBot`、`@gif`）、`external_reply`、`story` 不再无条件直接判广告封禁/禁言，必须同时携带外链、外链按钮、高危广告词或引流/返利意图才触发拦截。

## 0.2.3

- **清理系统消息保持静默**：`GO_SERVICE_CLEANUP`（清理入群/退群/改名等系统消息）不再在群内发送「已清理消息（原因：清理系统消息）」提示，避免刷屏。

## 0.2.2

- **外链拦截改为低误杀「风险/拉人链」策略（不再一刀切拦截所有普通网站）**：
  - 「反垃圾治理 → 风险/拉人链」不再默认拦截所有未加白名单的普通网站（如 `miui.com`、`right.com.cn`、博客、文档站等均可正常发送）；
  - 仅精准拦截：外部 Telegram 拉人链/频道链（`t.me/+`、`t.me/joinchat`、非本群 `t.me/...`）、常见短链与站外引流跳转（`bit.ly`/`t.cn`/`wa.me`/`discord.gg` 等）、裸 IP 链接、高危垃圾后缀（`.tk`/`.ml`/`.icu` 等），以及带有诱导引流/返利词的外链；
  - 若需要严格禁止全部外链，仍可单独在「内容锁」中开启「🔗 禁外链」。

## 0.2.1

- **减少「陌生外链」误删常见官网/技术站点**：`blockedLinks` 内置常见可信技术与官方域名白名单（如 `miui.com`、`mi.com`、`openwrt.org`、`github.com`、`bilibili.com`、`google.com`、`apple.com` 等），避免正常技术讨论被误判为陌生外链删除（陌生域名与外部 `t.me/+` 拉人链仍正常拦截）。
- **所有自动删消息增加群内 15 秒自毁提示**：不再静默删消息，删除后会发一条 15 秒自动清理的提示说明具体命中原因。
- **所有禁言/封禁处罚同步私信通知群主与管理员（附一键撤销按钮）**：除群内处罚提示外，每次自动/超时禁言或封禁后均会向已启用的群管理员私信推送「🔔 处罚通知」，并附带 **「↩️ 撤销此处罚」** 按钮，发现误判可直接在私聊一键解除。

## 0.2.0

- **升级内置反灰产/收款引流广告拦截规则**：
  - 扩充内置高危广告词库至 36 条，新增覆盖 `小额收款`、`大额收款`、`无压金`/`无押金`/`免押金`、`车队收款`、`白资回款`、`走账代收`、`卡商对接`、`盘口直招`、`无前期费用`、`保底日结` 等灰产跑分与谐音变体；
  - 诱导引流规则新增识别 `@username` 联系方式与 `私我/私信/滴滴` 配合 `收款/回款/下发/走账/押金/压金/无套路/无前期/白资/黑U/放码/收码` 等利益词组合，同时保障正常群友 `@人` 闲聊不误伤。

## 0.1.9

- **新增「👮 管理员直接通过」按钮（入群验证 + 门外入群申请双覆盖）**：
  - 群内所有入群验证卡片（含私聊跳转按钮、高防图片入口与群内直接出题）底部新增「👮 管理员直接通过」按钮，群管理员（需限制成员权限）点击可一键放行并自动清理群内与私聊题面；
  - 私聊「📋 待办中心」新增待审批门外入群申请列表，支持管理员点击「✅ 直接批准入群」一键通过。
- **恢复并强化高防图片验证 120 秒超时封禁 + 群内提示消息**：`highDefense` 模式入群起严格按 120 秒计时，无论成员是否打开私聊，120 秒未完成验证一律自动封禁并在群内发出带 `[🛡️ 申诉]` 按钮的封禁提示，同时自动清理群内入口与私聊题面。

## 0.1.8

- **私聊验证通过后发送明确回执提示**：私聊完成入群验证并清理题面与群内跳转按钮后，在私聊中发送一条「✅ 验证通过！你在「群名」的发言限制已解除，现在可以回到群里聊天啦～」回执消息，不再只留一条空白 `/start`。

## 0.1.7

- **修复申诉通过/撤销后仍被 15 分钟冷却期卡住无法再次申诉的问题**：管理员同意申诉或撤销处罚时自动清空该成员的申诉冷却记录（`reze_appeal_cooldown`），并将重复申诉防刷冷却由 15 分钟缩短为 3 分钟。

## 0.1.6

- **放宽「密集自定义表情广告」判定阈值，避免误伤正常带图标的技术/长文分享**：不再把「≥6 个自定义表情 + ≥15 字」直接判广告；改为 **≥12 个自定义表情** 或 **≥8 个自定义表情且含外链/引流/返利意图** 才触发。
- **申诉通过/拒绝/撤销后同步更新群内处罚提示卡片**：管理员在私聊裁决申诉（同意解禁 / 拒绝申诉）或撤销/到期解除处罚时，自动编辑群内原处罚提示文案（如改为「✅ xxx 的申诉已通过，处罚已解除。」）并移除原 `[🛡️ 申诉]` 按钮。
- **群组改名自动同步**：群内收到 `new_chat_title` 改名事件时立即更新数据库群名；打开「⚙️ 我的管理群组」或点击「🔄 刷新列表」时也会实时向 Telegram 同步当前页群组的最新名称。

## 0.1.5

- **修复私聊跳转验证改变普通验证超时处罚的问题（Codex 复核）**：算术、渐进表情与关注频道开启「📩 私聊跳转验证」后，现在严格沿用原普通验证的 90 秒窗口与超时永久禁言（附申诉按钮）策略，不再误套用高防 10 分钟临时禁言；超时后自动清理群内跳转按钮与私聊验证题面，并新增私聊超时回归测试纳入 CI。

## 0.1.4

- **高防图片验证改版（直接点选 6 位数字答案）**：高防验证（`highDefense`）与预览菜单不再使用 0–9 键盘依次逐位输入，改为在验证码图片下方直接提供 6 个 6 位数字选项（3 行 × 2 列，含 1 个正确答案与 5 个相近干扰项），一键点选作答，保留 3 次容错上限并向后兼容升级前在途的旧键盘回调。

## 0.1.3

- **新增「📩 私聊跳转验证」开关（算术 / 渐进表情 / 关注频道 / 混合随机 均可转移到私聊作答）**：
  - 在私聊面板「🔐 入群验证」中新增 **「📩 私聊跳转验证」** 开关（`group_advanced_guard.verify_in_dm`，旧库启动自动补列并同步支持 `/copycfg`）；
  - 开启后，新成员入群仅在群内发一条 `@目标成员` 的跳转链接按钮（`https://t.me/<bot>?start=verify_<id>`），**仅目标用户本人有效**；点进私聊后下发真实的算术 / 表情 / 关注频道验证题（取代原先的一键通过按钮），答对自动解禁并删除群内跳转按钮与私聊验证题，超时自动处罚并清理。

## 0.1.2

- **优化「📩 私聊按钮验证（`privateButton`）」体验**：新成员入群后**固定在群内发送一条 @目标成员 的私聊跳转链接按钮**（`https://t.me/<bot>?start=verify_<id>`），严格校验仅目标用户本人点击有效（他人点击提示「验证入口无效或不属于你」），验证通过或超时后自动删除群内按钮与私聊验证卡片。

## 0.1.1

- **新增「📩 私聊按钮验证（`privateButton`）」模式（支持单选与混合验证池）**：新成员入群先临时禁言，优先直接私聊推送一键验证按钮（零群内消息）；若成员从未启动过 Bot 无法主动私聊，则在群内发一条极简跳转按钮，验证通过或超时后自动删除群内入口与私聊卡片，不刷屏群聊。
- **修复夜间锁群两处故障恢复缺口（Codex 复现）并加入 CI 故障注入回归测试**：
  1. `NightGroups` 同步返回夜间锁快照存在标志（`HasNightLock`），即使 Telegram 锁群成功但 `SetChatLock("locked")` 写库失败导致快照停留在 `pending`，次日早上仍会核对群权限并恢复发言、清理快照；
  2. `applyChatLock` 在夜间解锁核对发现群已恢复发言（如上次解锁后删快照失败）时，自动清理过期夜间快照并重置 `night_active`，确保下一晚正常触发锁群；全程继续严格保护管理员手动 `/lockall`。

## 0.1.0

- **私聊单面板防刷屏 + 一键关闭 + 群指令自动清理**：私聊打开新面板（`/start`、`/me`、`/help`、`/setbot` 跳转与向导回执）时自动删除上一条旧菜单消息，并新增「🗑️ 关闭面板」按钮；群内发送 `/setbot`、`/start@RezeGuardBot`、`/help` 自动删除管理员指令消息，回复卡片定时自毁（30s/45s），保持群聊与私聊整洁。
- **修复夜间静默 `night_active` 写库失败后次日漏解锁（Codex 复现）**：`NightGroups` 改为联查 `group_p0_chat_lock`，将 `source='night' AND state='locked'` 与 `night_active` 统一作为夜间生效状态真相源，即使锁群后写 `night_active` 失败，次日仍可自动恢复发言且继续严格保护管理员手动锁。

## 0.0.9

- 修复夜间静默写入快照后若 Telegram 锁群瞬时失败导致快照停留在 `pending` 时，后续夜间调度误判为已锁定而跳过重试的问题（仅重试 `source='night'` 且 `state='pending'` 的自有快照，继续严格保护管理员手动锁）。

## 0.0.8

- 修复混合验证抽到「高防键盘」时键盘回调未放行 `hybrid` 模式导致输入第一位即提示「验证已失效」的 Bug。
- 修复夜间静默期间管理员再执行手动 `/lockall` 时锁定来源未升级为 `manual`，导致次日早上夜间调度误解除管理员手动禁言的 Bug。

## 0.0.7

- **蕾塞（Reze）人设文案升级**：统一重写私聊控制台、帮助卡片、群内验证提示、超时静默与夜间模式文案；私聊 `/start` 去除版本号显示，拉群链接移除不必要的 `pin_messages` 权限（仅保留最小必需 3 项）。
- **修复新群拉人无反应与不入列表问题**：订阅 `my_chat_member` 在 Bot 入群/获权时自动写入 `groupinfo`；群内 `/start@RezeGuardBot` 等同 `/setbot` 自动弹出私聊管理面板；尚未转为超级群的普通群收到 `/start`/`/setbot` 时主动引导升级超级群，不再静默无反应。
- **修复夜间静默误解除管理员手动全员禁言（Codex 高优）**：群锁快照新增 `source` 列（`manual` vs `night`，兼容旧库自动补列），夜间模式绝不覆盖或误解除管理员手动 `/lockall`；`NightGroups` 改为按 `group_id` 游标分页遍历全部群。
- **优化「我的管理群组」**：支持多页翻页与有界并发核权（最多 6 并发），突破 50 群上限。
- **新增 5 项高实用功能**：
  - **🎲 混合验证**：私聊面板多选验证方式池（算术 / 渐进表情 / 关注频道 / 高防键盘），新成员入群随机抽一种出题并完整衔接超时与申诉闭环；
  - **📋 私聊待办中心**：按群集中查看积压申诉与举报，一键弹出受鉴权绑定的裁决卡片；
  - **🔬 规则试跑演练**：私聊输入样本文字，零副作用解释命中的全部规则与拟执行动作；
  - **🩺 权限与投递自检**：一键核验 Bot 在本群的删消息、限制成员、邀请审批及日志频道发布权限；
  - **👤 成员自查（`/me`）**：成员私聊查看自己的处罚、到期时间与申诉进度；
  - 扩展 `serviceMessage` 覆盖全类 Telegram 系统提示消息，并兼容普通群系统消息清理。

## 0.0.6

- 重构 `/copycfg` 为单事务原子写入（`MySQL.CopyGroupConfig`），任一步失败自动全量回滚不残留半截配置，并按实际 `RowsAffected()` 准确报告新增规则数与源群规则总数。

## 0.0.5

- 修复 `/warn` 在 Telegram 确认处罚前提前清零警告导致处罚失败时计数丢失的问题，改为确认处罚成功后再清零。
- 修复 `/copycfg` 忽略部分数据库写入错误的问题，所有写操作均严格校验错误后再返回成功提示。
- 修复夜间静默调度把「未取得权限快照」等非生效提示误判为锁群/解锁成功的问题（拆出 `applyChatLock` 显式返回是否实际生效）。
- 加固 `scripts/upgrade.sh` 与 `scripts/test-upgrade.sh` 的 MySQL 备份连接：改用 `127.0.0.1` TCP 协议并增加 3 次瞬态重试，消除首次初始化重启瞬间的 unix socket 连接竞争。

## 0.0.4

- 合并 Codex `v0.0.3` 安全审计加固：验证通过先持久化再解禁（防止 DB 异常导致已答对成员被超时误罚）、自动禁言/封禁开关统一要求「限制成员」权限、升级 `filippo.io/edwards25519` 至 `v1.1.1`（修复 `GO-2026-4503`）与 Go 最低版本至 `1.27.4`、旧库预检核验必需列、优化高频设置查询与升级脚本 `.env` 顺序。
- 分离验证超时调度与通知/审计/夜间模式调度协程，避免慢 API 请求拖延入群验证超时处理。
- 升级私聊可视化面板：新增「🔒 防广告与内容锁」与「💬 欢迎语/群规/日志」面板，并支持点按钮直接发文字的交互向导（设置欢迎语、欢迎语自毁秒数、群规、本地关键词/域名/`@账号` 规则及删除列表、域名白名单、日志频道绑定、慢速模式档位，随时 `/cancel` 取消）。
- 补齐老 Java 核心群管与超强反广告能力：内置 24 条高危中文广告词 + 纯文本诱导引流意图 + 密集 `custom_emoji` / `via_bot` / 外链按钮 / `external_reply` / `story` 拦截（处罚支持删/禁言/封禁并接入申诉闭环）、4 种内容锁与新人冷启动保护、`/warn`/`/unwarn`/`/warns` 警告阶梯、`/purge` 批量清屏、`/nightmode` 北京时间定时静默与 `/exportcfg`/`/copycfg` 跨群配置复制。

## 0.0.3

- 全量重构私聊交互界面：新增 `/setbot` 直达私聊可视化群组管理面板（原地刷新、权限实时核验），覆盖「我的管理群组」「群组总览」「入群验证设置」「反垃圾与内容治理」「群务与开关」全套按钮面板，重写 `/start` 主页与 `/help` 速查卡片，不再在私聊堆砌原始群指令。
- 启动时自动按私聊 / 群成员 / 群管理员三套作用域注册 Telegram `/` 命令菜单（`SetMyCommands`）。
- 修复严重逻辑缺陷：普通入群验证模式（算术 / 渐进表情 / 关注关联频道）在入群时先临时禁言防止 90 秒窗口内刷屏，验证通过自动解禁，发题失败自动回滚解禁，90 秒超时自动转为永久禁言并附「🛡️ 申诉」按钮。
- GHCR 镜像发布同步补充 `:latest` 标签（同时保留完整 `sha-<40位SHA>`、版本标签与固定 `@sha256:...`）。

## 0.0.2

- 恢复适配 Go 版的 VPS 安全升级脚本 `scripts/upgrade.sh`（支持 `main` 或精确 SHA、自动备份配置/MySQL/Redis、自动从运行中 MySQL 容器同步 `MYSQL_ROOT_PASSWORD` 到 `600` 权限 `.env`、升级前执行 `-check` 预检），并补充 `.env.example` 与 `/.env` 忽略规则。
- 修复 `confirmTimeoutUpdate` 漏判 `emoji` / `joinChannel` 普通 90 秒验证模式的延迟回补问题。
- 补齐私聊 `/start` 交互按钮（一键拉群直授管理员、验证预览入口）与群管命令 `/trust`、`/untrust`、`/dryrun`。
- 管理员裁决申诉后，联动清空该案在所有管理员私聊与日志频道已投递申诉卡片的按钮。

## 0.0.1

- 首个 Go 版本，支持 Long Polling、Webhook 和 Docker 单进程镜像。
- 提供群管执法、附件和贴纸控制、日志撤销、举报与申诉、链接白名单、矩阵广告拦截、入群审批、Bio 检查、欢迎语、群规、资料和注销账号扫描。
- 私聊可预览算术、渐进表情、关联频道和图片键盘验证。普通验证超时后确认永久禁言并发通知，高防挑战超时保留临时限制。
- 兼容已有 MySQL 8 群配置和审计表、审计游标、旧临时封禁，以及现有配置与 Redis 接口。
