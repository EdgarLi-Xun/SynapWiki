package httpx

import (
	"context"
	"net/http"
	"sort"
	"strconv"
	"strings"
)

type localeContextKey struct{}

// WithLocale 将请求语言写入上下文，供不直接持有 *http.Request 的服务层使用。
func WithLocale(ctx context.Context, locale string) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	norm := NormalizeLocale(locale)
	if norm == "" {
		norm = LocaleZH
	}
	return context.WithValue(ctx, localeContextKey{}, norm)
}

// LocaleFromContext 从上下文读取请求语言，缺省返回 zh-CN。
func LocaleFromContext(ctx context.Context) string {
	if ctx != nil {
		if v, ok := ctx.Value(localeContextKey{}).(string); ok {
			if norm := NormalizeLocale(v); norm != "" {
				return norm
			}
		}
	}
	return LocaleZH
}

const (
	// LocaleZH 简体中文区域标识。
	LocaleZH = "zh-CN"
	// LocaleEN 英文区域标识。
	LocaleEN = "en-US"
)

// NormalizeLocale 将原始语言标签归一化为受支持的区域标识，无法识别时返回空字符串。
func NormalizeLocale(raw string) string {
	v := strings.ToLower(strings.TrimSpace(raw))
	if v == "" {
		return ""
	}
	if strings.HasPrefix(v, "en") {
		return LocaleEN
	}
	if strings.HasPrefix(v, "zh") {
		return LocaleZH
	}
	return ""
}

type langPref struct {
	locale string
	q      float64
	order  int
}

// ParseAcceptLanguage 解析 HTTP Accept-Language 权重并返回最匹配的受支持语言。
func ParseAcceptLanguage(header string) string {
	if strings.TrimSpace(header) == "" {
		return ""
	}
	prefs := []langPref{}
	for idx, part := range strings.Split(header, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		segs := strings.Split(part, ";")
		loc := NormalizeLocale(segs[0])
		if loc == "" {
			continue
		}
		q := 1.0
		for _, seg := range segs[1:] {
			seg = strings.TrimSpace(seg)
			if strings.HasPrefix(strings.ToLower(seg), "q=") {
				if parsed, err := strconv.ParseFloat(strings.TrimSpace(seg[2:]), 64); err == nil {
					q = parsed
				}
			}
		}
		if q <= 0 {
			continue
		}
		prefs = append(prefs, langPref{locale: loc, q: q, order: idx})
	}
	if len(prefs) == 0 {
		return ""
	}
	sort.Slice(prefs, func(i, j int) bool {
		if prefs[i].q != prefs[j].q {
			return prefs[i].q > prefs[j].q
		}
		return prefs[i].order < prefs[j].order
	})
	return prefs[0].locale
}

// ResolveLocale 按 X-Locale > ?lang= > locale Cookie > Accept-Language > zh-CN 解析请求语言。
func ResolveLocale(r *http.Request) string {
	if r != nil {
		if loc := NormalizeLocale(r.Header.Get("X-Locale")); loc != "" {
			return loc
		}
		if r.URL != nil {
			if loc := NormalizeLocale(r.URL.Query().Get("lang")); loc != "" {
				return loc
			}
		}
		if c, err := r.Cookie("locale"); err == nil {
			if loc := NormalizeLocale(c.Value); loc != "" {
				return loc
			}
		}
		if loc := ParseAcceptLanguage(r.Header.Get("Accept-Language")); loc != "" {
			return loc
		}
	}
	return LocaleZH
}

// IsEnglish 判断当前请求是否应返回英文响应。
func IsEnglish(r *http.Request) bool {
	return ResolveLocale(r) == LocaleEN
}

// TranslateErrorMessage 在英文请求下将后端默认中文错误文案映射为英文。
func TranslateErrorMessage(r *http.Request, message string) string {
	if !IsEnglish(r) {
		return message
	}
	if en, ok := errorMessagesEN[message]; ok {
		return en
	}
	return message
}

var errorMessagesEN = map[string]string{
	"Bot 令牌校验失败":                                                      "Bot token verification failed.",
	"Git 回写失败，请检查令牌权限与分支":                                             "Git push failed. Please check token permissions and branch.",
	"Obsidian Vault 导入失败":                                             "Obsidian Vault import failed.",
	"RAG 评测操作失败":                                                      "RAG evaluation operation failed.",
	"SSO 授权地址无效":                                                      "Invalid SSO authorization URL.",
	"Setup Token 无效":                                                  "Invalid Setup Token.",
	"Vault 压缩包超出 100MB 上限":                                            "Vault archive exceeds the 100 MB limit.",
	"Webhook 签名校验失败":                                                  "Webhook signature verification failed.",
	"不支持流式输出":                                                         "Streaming output is not supported.",
	"不支持的机器人渠道":                                                       "Unsupported bot channel.",
	"不能移除或降级空间拥有者":                                                    "Cannot remove or demote the space owner.",
	"仅支持 PNG/JPEG/GIF/WebP 图片且不超过 10MB":                               "Only PNG/JPEG/GIF/WebP images up to 10 MB are supported.",
	"仅支持 PNG/JPEG/GIF/WebP 图片且不超过 2MB":                                "Only PNG/JPEG/GIF/WebP images up to 2 MB are supported.",
	"仅支持 none / webdav / s3":                                          "Only none / webdav / s3 are supported.",
	"仅支持指定 DATA_DIR/backups/ 目录下的 .sw-backup.tar.gz(.enc) 文件名":       "Only .sw-backup.tar.gz(.enc) filenames under DATA_DIR/backups/ are allowed.",
	"仓库地址或提供方无效（仅允许公网 URL）":                                           "Invalid repository URL or provider (public URLs only).",
	"仓库拉取同步失败":                                                        "Repository pull sync failed.",
	"令牌不存在":                                                           "Token not found.",
	"令牌名称、权限范围或有效期无效":                                                 "Invalid token name, scopes, or expiration.",
	"令牌标识无效":                                                          "Invalid token ID.",
	"任务类型或主模型标识无效":                                                    "Invalid task type or primary model ID.",
	"会话或消息不存在":                                                        "Conversation or message not found.",
	"会话标识无效":                                                          "Invalid conversation ID.",
	"保存备份策略失败":                                                        "Failed to save backup policy.",
	"保存配置失败":                                                          "Failed to save settings.",
	"偏好设置无效":                                                          "Invalid preferences.",
	"内容不能为空或参数无效":                                                     "Content cannot be empty or parameters are invalid.",
	"出于安全限制，仅允许访问公网 http/https 地址":                                    "For security, only public http/https URLs are allowed.",
	"分享参数无效":                                                          "Invalid share parameters.",
	"分享链接不存在或已失效":                                                     "Share link not found or expired.",
	"分享链接标识无效":                                                        "Invalid share link ID.",
	"创建会话失败":                                                          "Failed to create conversation.",
	"创建备份任务失败":                                                        "Failed to create backup job.",
	"创建模板失败":                                                          "Failed to create template.",
	"创建访问令牌失败":                                                        "Failed to create access token.",
	"删除失败或无权限":                                                        "Delete failed or permission denied.",
	"包含无权访问的空间":                                                       "Contains a space you do not have access to.",
	"参数无效":                                                            "Invalid parameters.",
	"吊销令牌失败":                                                          "Failed to revoke token.",
	"同步参数无效":                                                          "Invalid sync parameters.",
	"同步失败":                                                            "Sync failed.",
	"同步映射标识无效":                                                        "Invalid sync link ID.",
	"同步配置不存在":                                                         "Sync configuration not found.",
	"团队目标自上次同步后已被独立修改，请确认是否覆盖":                                        "The team target was modified independently since the last sync. Please confirm overwrite.",
	"基础信息格式无效（显示名 1~80 字，用户名 3~64 位字母/数字/._-，邮箱需合法）":                  "Invalid profile format (display name 1–80 chars, username 3–64 letters/digits/._-, valid email).",
	"增量备份失败":                                                          "Incremental backup failed.",
	"备份包上传解析失败或超过上限":                                                  "Failed to parse uploaded backup archive or size limit exceeded.",
	"备份包校验失败（清单、版本或 SHA-256 不匹配）":                                     "Backup verification failed (manifest, version, or SHA-256 mismatch).",
	"备份包解密失败，请核对解密口令或文件完整性":                                           "Backup decryption failed. Check passphrase and file integrity.",
	"备份完整性校验失败":                                                       "Backup integrity verification failed.",
	"备份文件不存在或尚未完成":                                                    "Backup file not found or not yet ready.",
	"备份标识无效":                                                          "Invalid backup ID.",
	"备份类型参数无效（单空间备份必须指定 scope_space_id）":                             "Invalid backup type parameters (scope_space_id is required for space backups).",
	"头像不存在":                                                           "Avatar not found.",
	"头像图片不能超过 2MB":                                                    "Avatar image cannot exceed 2 MB.",
	"头像存储未初始化":                                                        "Avatar storage is not initialized.",
	"头像文件不能为空":                                                        "Avatar file cannot be empty.",
	"密码输入无效（需填写当前密码，新密码 8~128 位且不同于当前密码）":                             "Invalid password input (current password required; new password must be 8–128 chars and different).",
	"导入内容超出限制（单次最多 2 MB、50 个阶段、500 个节点）":                              "Import exceeds limits (max 2 MB, 50 stages, 500 nodes per request).",
	"导入失败，请检查文件或地址":                                                   "Import failed. Please check the file or URL.",
	"导出失败":                                                            "Export failed.",
	"导出审计日志失败":                                                        "Failed to export audit logs.",
	"导出文件超过 32 MiB 上限":                                                "Export file exceeds the 32 MiB limit.",
	"导出文档命中疑似敏感凭证，已暂缓外发导出":                                            "Potential secrets detected in document; export paused.",
	"尚未配置 BOT_NOTIFY_WEBHOOK_URL":                                     "BOT_NOTIFY_WEBHOOK_URL is not configured.",
	"尚未配置 BOT_WEBHOOK_SECRET 与 BOT_USER_ID":                           "BOT_WEBHOOK_SECRET and BOT_USER_ID are not configured.",
	"尚未配置默认 Chat 对话模型":                                                "No default Chat model is configured.",
	"已使用的邀请无法撤销":                                                      "Used invitations cannot be revoked.",
	"当前密码错误":                                                          "Current password is incorrect.",
	"当前已通过环境变量 DISABLE_REGISTRATION 锁定为禁止注册，无法在界面修改":                  "Registration is locked to disabled by DISABLE_REGISTRATION and cannot be changed here.",
	"当前服务端未安装 Typst PDF 引擎，请使用浏览器打印（Ctrl+P）或安装 typst / 挂载 Gotenberg":  "Typst PDF engine is not installed. Use browser print (Ctrl+P) or install typst / configure Gotenberg.",
	"当前系统已禁止注册，请联系管理员创建账号":                                            "Registration is disabled. Please contact an administrator to create an account.",
	"当前账号未设置本地密码":                                                     "No local password is set for this account.",
	"当前连接不支持流式输出":                                                     "Streaming output is not supported on this connection.",
	"恢复或导入备份失败":                                                       "Failed to restore or import backup.",
	"成员不存在":                                                           "Member not found.",
	"打卡失败":                                                            "Check-in failed.",
	"打卡标识无效":                                                          "Invalid check-in ID.",
	"批量导出失败":                                                          "Batch export failed.",
	"批量导出文档命中疑似敏感凭证，已暂缓导出":                                            "Potential secrets detected in batch export documents; export paused.",
	"提问不能为空":                                                          "Question cannot be empty.",
	"操作失败":                                                            "Operation failed.",
	"数据库已配置":                                                          "Database is already configured.",
	"数据库连接信息不完整":                                                      "Database connection details are incomplete.",
	"数据库连接或扩展检测失败":                                                    "Database connection or extension check failed.",
	"数据库配置正在保存":                                                       "Database configuration is currently being saved.",
	"文档不存在或不属于当前空间":                                                   "Document not found or does not belong to this space.",
	"文档不存在或无权访问":                                                      "Document not found or access denied.",
	"文档信息不完整":                                                         "Document details are incomplete.",
	"文档已被其他人修改，请先刷新最新版本后再保存":                                          "Document was modified by someone else. Refresh to the latest version before saving.",
	"文档或 Git 同步配置不存在":                                                 "Document or Git sync configuration not found.",
	"文档标识冲突，请重试":                                                      "Document slug conflict. Please try again.",
	"文档标识无效":                                                          "Invalid document ID.",
	"无权上传附件":                                                          "No permission to upload attachments.",
	"无权修改该模板":                                                         "No permission to modify this template.",
	"无权写入目标空间":                                                        "No permission to write to the target space.",
	"无权创建模板":                                                          "No permission to create templates.",
	"无权同步该资源或写入目标团队空间":                                                "No permission to sync this resource or write to the target team space.",
	"无权向该空间导入":                                                        "No permission to import into this space.",
	"无权回写该空间文档":                                                       "No permission to push changes for this space.",
	"无权执行该操作":                                                         "Permission denied for this operation.",
	"无权操作该空间片段":                                                       "No permission to modify snippets in this space.",
	"无权操作该路线图或同步目标":                                                   "No permission to modify this roadmap or sync target.",
	"无权管理该分享链接":                                                       "No permission to manage this share link.",
	"无法保存附件记录":                                                        "Failed to save attachment record.",
	"无法创建临时文件":                                                        "Failed to create temporary file.",
	"无法解析 Vault ZIP":                                                  "Failed to parse Vault ZIP.",
	"无法解析上传内容":                                                        "Failed to parse upload content.",
	"无法解析上传文件":                                                        "Failed to parse uploaded file.",
	"无法解析头像上传内容（大小不超过 2MB）":                                           "Failed to parse avatar upload (max 2 MB).",
	"无法解析路线图（请上传 .md/.markdown/.txt 文件，并包含至少一个列表或任务节点）":               "Failed to parse roadmap (upload a .md/.markdown/.txt file with at least one list or task item).",
	"无法读取初始化状态":                                                       "Failed to read setup status.",
	"无法读取注册策略":                                                        "Failed to read registration policy.",
	"无法读取空间列表":                                                        "Failed to read space list.",
	"无法读取请求体":                                                         "Failed to read request body.",
	"显示名或角色取值无效":                                                      "Invalid display name or role.",
	"更新模板失败":                                                          "Failed to update template.",
	"更新配置失败":                                                          "Failed to update settings.",
	"服务内部异常，请稍后重试":                                                    "Internal server error. Please try again later.",
	"服务器备份目录下未找到该文件":                                                  "File not found in server backup directory.",
	"未启用节点自测模型服务":                                                     "Node quiz model service is not enabled.",
	"未配置单点登录":                                                         "Single sign-on (SSO) is not configured.",
	"标识无效":                                                            "Invalid ID.",
	"标题不能为空":                                                          "Title cannot be empty.",
	"标题与命令模板不能为空":                                                     "Title and command template cannot be empty.",
	"检测到疑似敏感凭证或私密连接串，已暂缓同步/发布":                                        "Potential secrets or private connection strings detected; sync/publish paused.",
	"检测到疑似敏感凭证或私密连接串，已暂缓操作":                                           "Potential secrets or private connection strings detected; action paused.",
	"检索失败":                                                            "Search failed.",
	"检索知识库失败":                                                         "Knowledge base retrieval failed.",
	"模型标识无效":                                                          "Invalid model ID.",
	"模型配置不存在":                                                         "Model configuration not found.",
	"模型配置参数无效，请检查类型、地址与模型标识":                                          "Invalid model configuration. Check types, base URL, and model identifier.",
	"模型配置操作失败":                                                        "Model configuration operation failed.",
	"模板不存在":                                                           "Template not found.",
	"模板名称与内容不能为空":                                                     "Template name and content cannot be empty.",
	"模板标识无效":                                                          "Invalid template ID.",
	"求补档条目或空间不存在":                                                     "Doc request or space not found.",
	"注册模式取值无效（仅支持 disabled、invite_only 或 open）":                      "Invalid registration mode (must be disabled, invite_only, or open).",
	"消息标识无效":                                                          "Invalid message ID.",
	"源资源、同步映射或目标团队空间不存在":                                              "Source resource, sync link, or target team space not found.",
	"源资源标识无效":                                                         "Invalid source resource ID.",
	"片段或空间不存在":                                                        "Snippet or space not found.",
	"片段标识无效":                                                          "Invalid snippet ID.",
	"生成授权状态失败":                                                        "Failed to generate authorization state.",
	"用例标识无效":                                                          "Invalid eval case ID.",
	"用户不存在":                                                           "User not found.",
	"用户信息无效（显示名 1~80 字，用户名 3~64 位字母/数字/._-，邮箱需合法，密码 8~128 位，角色仅支持 admin/member/viewer）": "Invalid user info (display name 1–80 chars, username 3–64 letters/digits/._-, valid email, password 8–128 chars, role admin/member/viewer).",
	"用户名或密码错误":                                                        "Incorrect username or password.",
	"用户名或邮箱已存在":                                                       "Username or email already exists.",
	"用户标识无效":                                                          "Invalid user ID.",
	"登录已失效":                                                           "Session expired.",
	"登录已失效，请重新登录":                                                     "Session expired. Please sign in again.",
	"目标内容自上次同步后已被独立修改，请确认是否覆盖":                                        "Target content was modified independently since the last sync. Please confirm overwrite.",
	"目标必须是团队共享空间":                                                     "Target must be a team shared space.",
	"目标文档检测到疑似敏感凭证，已暂缓生成分享链接":                                         "Potential secrets detected in document; share link creation paused.",
	"目标标识无效":                                                          "Invalid target ID.",
	"目标用户不存在":                                                         "Target user not found.",
	"目标语言代码无效（如 en-US、ja-JP）":                                         "Invalid target locale code (e.g. en-US, ja-JP).",
	"空间不存在":                                                           "Space not found.",
	"空间不存在或无权访问":                                                      "Space not found or access denied.",
	"空间信息不完整":                                                         "Space details are incomplete.",
	"空间导出失败":                                                          "Space export failed.",
	"空间或成员已存在":                                                        "Space or member already exists.",
	"空间标识无效":                                                          "Invalid space ID.",
	"筛选参数无效":                                                          "Invalid filter parameters.",
	"系统已初始化，恢复入口已锁定":                                                  "System is already initialized; restore endpoint is locked.",
	"系统已完成初始化":                                                        "System is already initialized.",
	"系统至少需保留一名管理员":                                                    "At least one administrator must remain.",
	"缺少头像文件":                                                          "Avatar file is required.",
	"缺少文件":                                                            "File is required.",
	"节点标识无效":                                                          "Invalid node ID.",
	"视觉模型提取失败":                                                        "Vision model extraction failed.",
	"订阅名称、目标类型或公网 URL 无效":                                             "Invalid feed name, target type, or public URL.",
	"订阅或空间不存在":                                                        "Subscription or space not found.",
	"订阅拉取失败":                                                          "Failed to poll RSS feed.",
	"订阅标识无效":                                                          "Invalid subscription ID.",
	"访问密码错误":                                                          "Incorrect access password.",
	"评测用例或空间不存在":                                                      "Eval case or space not found.",
	"评论标识无效":                                                          "Invalid comment ID.",
	"该备份包不是有效的单空间迁移包":                                                 "This archive is not a valid space migration package.",
	"该备份包已加密，请输入解密口令":                                                 "This backup archive is encrypted. Please enter the passphrase.",
	"请上传 .sw-backup.tar.gz 或 .enc 备份文件":                              "Please upload a .sw-backup.tar.gz or .enc backup file.",
	"请上传 Confluence 导出包 (.zip/.html/.xml)":                            "Please upload a Confluence export (.zip/.html/.xml).",
	"请上传 Obsidian Vault .zip":                                         "Please upload an Obsidian Vault .zip archive.",
	"请先在系统设置中配置默认 Chat 对话模型":                                          "Please configure a default Chat model in Settings first.",
	"请先在系统设置中配置默认 VLM 视觉模型":                                           "Please configure a default VLM vision model in Settings first.",
	"请先完成初始化":                                                         "Please complete initial setup first.",
	"请先完成数据库配置":                                                       "Please complete database configuration first.",
	"请先登录":                                                            "Please sign in first.",
	"请求体无效":                                                           "Invalid request body.",
	"请求参数无效":                                                          "Invalid request parameters.",
	"请求参数无效或操作失败":                                                     "Invalid request parameters or operation failed.",
	"请求标识无效":                                                          "Invalid request ID.",
	"请求过于频繁，请稍后重试":                                                    "Too many requests. Please try again later.",
	"请至少选择一个文件":                                                       "Please select at least one file.",
	"请至少选择一篇有效文档（最多 100 篇）":                                           "Please select at least one valid document (max 100).",
	"请输入需要深度综合的问题":                                                    "Please enter a question for deep synthesis.",
	"请选择有效内容与操作类型":                                                    "Please select valid content and action type.",
	"读取 AI 用量统计失败":                                                    "Failed to read AI usage stats.",
	"读取上传文件失败":                                                        "Failed to read uploaded file.",
	"读取会话失败":                                                          "Failed to read conversation.",
	"读取备份文件失败":                                                        "Failed to read backup file.",
	"读取备份记录失败":                                                        "Failed to read backup records.",
	"读取头像文件失败":                                                        "Failed to read avatar file.",
	"读取存储统计失败":                                                        "Failed to read storage usage.",
	"读取审计日志失败":                                                        "Failed to read audit logs.",
	"读取审计概览失败":                                                        "Failed to read audit overview.",
	"读取访问令牌失败":                                                        "Failed to read access tokens.",
	"读取默认 Chat 模型失败":                                                  "Failed to read default Chat model.",
	"资源不存在或无权访问":                                                      "Resource not found or access denied.",
	"跨站请求已被拒绝":                                                        "Cross-site request rejected.",
	"路由标识无效":                                                          "Invalid route ID.",
	"路线图、节点或笔记不存在":                                                    "Roadmap, node, or note not found.",
	"路线图或打卡参数无效":                                                      "Invalid roadmap or check-in parameters.",
	"路线图标识无效":                                                         "Invalid roadmap ID.",
	"邀请有效期格式无效（需大于 0 且不超过 720h）":                                      "Invalid invitation expiration (must be > 0 and <= 720h).",
	"邀请标识无效":                                                          "Invalid invitation ID.",
	"邀请码无效或已过期":                                                       "Invalid or expired invitation code.",
	"邀请角色或有效期无效（角色仅支持 member/viewer，有效期不超过 30 天）":                     "Invalid invite role or expiration (role member/viewer, max 30 days).",
	"邀请记录不存在":                                                         "Invitation not found.",
	"配置标识无效":                                                          "Invalid config ID.",
	"闪念或空间不存在":                                                        "Inbox item or space not found.",
	"闪念标识无效":                                                          "Invalid inbox item ID.",
	"问题内容不能为空":                                                        "Question cannot be empty.",
	"附件不存在或无权访问":                                                      "Attachment not found or access denied.",
	"附件标识无效":                                                          "Invalid attachment ID.",
	"需要空间管理权限":                                                        "Space management permission required.",
	"需要管理员权限":                                                         "Administrator permission required.",
	"默认个人空间标识已被占用，请更换用户名":                                              "Default personal space slug is already taken. Please choose another username.",
}
