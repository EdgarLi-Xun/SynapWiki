-- +goose Up
-- 迁移说明：为全部业务表及列写入 PostgreSQL 库内备注（COMMENT ON），便于客户端查看表结构含义
-- 备注文本与既有迁移文件中的中文说明保持一致；不改表结构与数据

-- 用户表：保存账户身份、认证信息、全局角色及个人偏好设置
COMMENT ON TABLE users IS '用户表：保存账户身份、认证信息、全局角色及个人偏好设置';
-- 用户主键 UUID，默认随机生成
COMMENT ON COLUMN users.id IS '用户主键 UUID，默认随机生成';
-- 用户邮箱，全局唯一
COMMENT ON COLUMN users.email IS '用户邮箱，全局唯一';
-- 用户登录名/句柄，全局唯一
COMMENT ON COLUMN users.username IS '用户登录名/句柄，全局唯一';
-- 用户显示名称
COMMENT ON COLUMN users.display_name IS '用户显示名称';
-- 密码哈希值；使用外部认证方式时可为空
COMMENT ON COLUMN users.password_hash IS '密码哈希值；使用外部认证方式时可为空';
-- 用户头像 URL，可为空
COMMENT ON COLUMN users.avatar_url IS '用户头像 URL，可为空';
-- 全局角色：admin（管理员）、member（普通成员）、viewer（只读访客），默认 member
COMMENT ON COLUMN users.global_role IS '全局角色：admin（管理员）、member（普通成员）、viewer（只读访客），默认 member';
-- 用户个人偏好设置 JSONB 对象，默认空对象
COMMENT ON COLUMN users.preferences IS '用户个人偏好设置 JSONB 对象，默认空对象';
-- 用户记录创建时间
COMMENT ON COLUMN users.created_at IS '用户记录创建时间';
-- 用户记录最后更新时间
COMMENT ON COLUMN users.updated_at IS '用户记录最后更新时间';
-- 用户令牌版本号，默认 0；签发 JWT 时写入，校验时比对
COMMENT ON COLUMN users.token_version IS '用户令牌版本号，默认 0；签发 JWT 时写入，校验时比对';
-- 外部单点登录提供方标识（如 oidc、github、gitlab），可为空
COMMENT ON COLUMN users.sso_provider IS '外部单点登录提供方标识（如 oidc、github、gitlab），可为空';
-- 外部单点登录平台中的用户唯一主体标识（subject），可为空
COMMENT ON COLUMN users.sso_subject IS '外部单点登录平台中的用户唯一主体标识（subject），可为空';

-- 知识空间表：支持个人空间与团队空间及默认视图、可见性配置
COMMENT ON TABLE spaces IS '知识空间表：支持个人空间与团队空间及默认视图、可见性配置';
-- 空间主键 UUID，默认随机生成
COMMENT ON COLUMN spaces.id IS '空间主键 UUID，默认随机生成';
-- 空间 URL 标识，全局唯一
COMMENT ON COLUMN spaces.slug IS '空间 URL 标识，全局唯一';
-- 空间名称
COMMENT ON COLUMN spaces.name IS '空间名称';
-- 空间简介描述，可为空
COMMENT ON COLUMN spaces.description IS '空间简介描述，可为空';
-- 空间类型：personal（个人空间）、team（团队空间）
COMMENT ON COLUMN spaces.space_type IS '空间类型：personal（个人空间）、team（团队空间）';
-- 空间默认视图类型：rfc、tech_doc、faq、blog、roadmap，默认 tech_doc
COMMENT ON COLUMN spaces.default_view IS '空间默认视图类型：rfc、tech_doc、faq、blog、roadmap，默认 tech_doc';
-- 空间可见性：private、internal、link、public，默认 private
COMMENT ON COLUMN spaces.visibility IS '空间可见性：private、internal、link、public，默认 private';
-- 空间所有者用户 ID，外键关联 users.id
COMMENT ON COLUMN spaces.owner_id IS '空间所有者用户 ID，外键关联 users.id';
-- 空间扩展配置 JSONB 对象，默认空对象
COMMENT ON COLUMN spaces.settings IS '空间扩展配置 JSONB 对象，默认空对象';
-- 空间创建时间
COMMENT ON COLUMN spaces.created_at IS '空间创建时间';
-- 空间最后更新时间
COMMENT ON COLUMN spaces.updated_at IS '空间最后更新时间';

-- 空间成员表：维护用户与空间的多对多归属及空间级角色
COMMENT ON TABLE space_members IS '空间成员表：维护用户与空间的多对多归属及空间级角色';
-- 所属空间 ID，空间删除时级联删除成员记录
COMMENT ON COLUMN space_members.space_id IS '所属空间 ID，空间删除时级联删除成员记录';
-- 成员用户 ID，用户删除时级联删除成员记录
COMMENT ON COLUMN space_members.user_id IS '成员用户 ID，用户删除时级联删除成员记录';
-- 空间内角色：admin（管理员）、editor（编辑者）、viewer（只读查看），默认 editor
COMMENT ON COLUMN space_members.role IS '空间内角色：admin（管理员）、editor（编辑者）、viewer（只读查看），默认 editor';
-- 加入空间时间
COMMENT ON COLUMN space_members.joined_at IS '加入空间时间';

-- 分享链接表：管理空间、文档或路线图的外部分享令牌及访问控制
COMMENT ON TABLE share_links IS '分享链接表：管理空间、文档或路线图的外部分享令牌及访问控制';
-- 分享记录主键 UUID
COMMENT ON COLUMN share_links.id IS '分享记录主键 UUID';
-- 分享访问令牌，全局唯一
COMMENT ON COLUMN share_links.token IS '分享访问令牌，全局唯一';
-- 分享目标类型：space（空间）、document（文档）、roadmap（路线图）
COMMENT ON COLUMN share_links.target_type IS '分享目标类型：space（空间）、document（文档）、roadmap（路线图）';
-- 分享目标记录 ID
COMMENT ON COLUMN share_links.target_id IS '分享目标记录 ID';
-- 创建该分享链接的用户 ID，外键关联 users.id
COMMENT ON COLUMN share_links.created_by IS '创建该分享链接的用户 ID，外键关联 users.id';
-- 访问口令哈希；无需口令保护时为空
COMMENT ON COLUMN share_links.password_hash IS '访问口令哈希；无需口令保护时为空';
-- 是否允许通过该分享链接使用 AI 问答，默认 false
COMMENT ON COLUMN share_links.allow_ai_qa IS '是否允许通过该分享链接使用 AI 问答，默认 false';
-- 分享链接过期时间；为空表示永不过期
COMMENT ON COLUMN share_links.expires_at IS '分享链接过期时间；为空表示永不过期';
-- 分享链接吊销时间；为空表示未吊销
COMMENT ON COLUMN share_links.revoked_at IS '分享链接吊销时间；为空表示未吊销';
-- 分享链接创建时间
COMMENT ON COLUMN share_links.created_at IS '分享链接创建时间';

-- API 访问令牌表：保存个人程序化访问凭证的哈希、权限范围与空间白名单
COMMENT ON TABLE api_tokens IS 'API 访问令牌表：保存个人程序化访问凭证的哈希、权限范围与空间白名单';
-- 令牌记录主键 UUID
COMMENT ON COLUMN api_tokens.id IS '令牌记录主键 UUID';
-- 令牌所属用户 ID，用户删除时级联删除令牌
COMMENT ON COLUMN api_tokens.user_id IS '令牌所属用户 ID，用户删除时级联删除令牌';
-- 令牌备注名称
COMMENT ON COLUMN api_tokens.name IS '令牌备注名称';
-- 令牌明文前缀（用于界面展示与识别，不含完整密钥）
COMMENT ON COLUMN api_tokens.token_prefix IS '令牌明文前缀（用于界面展示与识别，不含完整密钥）';
-- 令牌哈希值，全局唯一
COMMENT ON COLUMN api_tokens.token_hash IS '令牌哈希值，全局唯一';
-- 授权范围数组，默认仅授予 read
COMMENT ON COLUMN api_tokens.scopes IS '授权范围数组，默认仅授予 read';
-- 允许访问的空间 ID 白名单；为空表示不按此字段额外限制
COMMENT ON COLUMN api_tokens.allowed_spaces IS '允许访问的空间 ID 白名单；为空表示不按此字段额外限制';
-- 最近一次使用时间，可为空
COMMENT ON COLUMN api_tokens.last_used_at IS '最近一次使用时间，可为空';
-- 令牌过期时间；为空表示永不过期
COMMENT ON COLUMN api_tokens.expires_at IS '令牌过期时间；为空表示永不过期';
-- 令牌创建时间
COMMENT ON COLUMN api_tokens.created_at IS '令牌创建时间';

-- 文档主表：承载目录与正文节点、树形路径、治理/鲜活度状态、AI 索引及来源元数据
COMMENT ON TABLE documents IS '文档主表：承载目录与正文节点、树形路径、治理/鲜活度状态、AI 索引及来源元数据';
-- 文档主键 UUID
COMMENT ON COLUMN documents.id IS '文档主键 UUID';
-- 所属空间 ID，空间删除时级联删除文档
COMMENT ON COLUMN documents.space_id IS '所属空间 ID，空间删除时级联删除文档';
-- 父级文档/文件夹 ID；顶级节点为空，父节点删除时置空
COMMENT ON COLUMN documents.parent_id IS '父级文档/文件夹 ID；顶级节点为空，父节点删除时置空';
-- ltree 层级树路径，用于高效祖先/子树查询
COMMENT ON COLUMN documents.tree_path IS 'ltree 层级树路径，用于高效祖先/子树查询';
-- 同级节点排序权重，默认 0
COMMENT ON COLUMN documents.sort_order IS '同级节点排序权重，默认 0';
-- 是否为文件夹节点，默认 false
COMMENT ON COLUMN documents.is_folder IS '是否为文件夹节点，默认 false';
-- 空间内 URL 标识 slug
COMMENT ON COLUMN documents.slug IS '空间内 URL 标识 slug';
-- 文档标题
COMMENT ON COLUMN documents.title IS '文档标题';
-- 文档类型：rfc、tech_doc、faq、blog，默认 tech_doc
COMMENT ON COLUMN documents.doc_type IS '文档类型：rfc、tech_doc、faq、blog，默认 tech_doc';
-- 文档 Markdown 正文内容，默认空串
COMMENT ON COLUMN documents.content_md IS '文档 Markdown 正文内容，默认空串';
-- 文档摘要，可为空
COMMENT ON COLUMN documents.summary IS '文档摘要，可为空';
-- 文档前置元数据 Frontmatter（JSONB），默认空对象
COMMENT ON COLUMN documents.frontmatter IS '文档前置元数据 Frontmatter（JSONB），默认空对象';
-- 文档标签数组，默认空数组
COMMENT ON COLUMN documents.tags IS '文档标签数组，默认空数组';
-- 文档生命周期状态：draft、in_review、approved、published、deprecated，默认 draft
COMMENT ON COLUMN documents.status IS '文档生命周期状态：draft、in_review、approved、published、deprecated，默认 draft';
-- 文档级可见性覆盖：private、internal、link、public；为空表示继承空间默认可见性
COMMENT ON COLUMN documents.visibility IS '文档级可见性覆盖：private、internal、link、public；为空表示继承空间默认可见性';
-- 文档负责人用户 ID，外键关联 users.id
COMMENT ON COLUMN documents.owner_id IS '文档负责人用户 ID，外键关联 users.id';
-- 周期性复审间隔天数，可为空
COMMENT ON COLUMN documents.review_cycle_days IS '周期性复审间隔天数，可为空';
-- 最近一次确认内容准确的时间，默认当前时间
COMMENT ON COLUMN documents.last_verified_at IS '最近一次确认内容准确的时间，默认当前时间';
-- 下一次计划复审时间，可为空
COMMENT ON COLUMN documents.next_review_at IS '下一次计划复审时间，可为空';
-- 是否从 AI 检索与索引中排除，默认 false
COMMENT ON COLUMN documents.exclude_from_ai IS '是否从 AI 检索与索引中排除，默认 false';
-- AI 索引构建状态：pending、indexing、ready、failed、excluded，默认 pending
COMMENT ON COLUMN documents.index_status IS 'AI 索引构建状态：pending、indexing、ready、failed、excluded，默认 pending';
-- 索引失败时的错误信息，可为空
COMMENT ON COLUMN documents.index_error IS '索引失败时的错误信息，可为空';
-- 文档内容哈希（用于变更检测与增量索引），可为空
COMMENT ON COLUMN documents.content_hash IS '文档内容哈希（用于变更检测与增量索引），可为空';
-- 敏感信息扫描状态：unchecked、clean、warning、bypassed，默认 unchecked
COMMENT ON COLUMN documents.secret_scan_state IS '敏感信息扫描状态：unchecked、clean、warning、bypassed，默认 unchecked';
-- 文档来源类型：manual、git、url、import、checkin、roadmap，默认 manual
COMMENT ON COLUMN documents.source_type IS '文档来源类型：manual、git、url、import、checkin、roadmap，默认 manual';
-- 文档来源附加元数据 JSONB 对象，默认空对象
COMMENT ON COLUMN documents.source_meta IS '文档来源附加元数据 JSONB 对象，默认空对象';
-- 文档发布时间；未发布时为空
COMMENT ON COLUMN documents.published_at IS '文档发布时间；未发布时为空';
-- 创建者用户 ID，外键关联 users.id
COMMENT ON COLUMN documents.created_by IS '创建者用户 ID，外键关联 users.id';
-- 最后修改者用户 ID，外键关联 users.id
COMMENT ON COLUMN documents.updated_by IS '最后修改者用户 ID，外键关联 users.id';
-- 文档创建时间
COMMENT ON COLUMN documents.created_at IS '文档创建时间';
-- 文档最后更新时间
COMMENT ON COLUMN documents.updated_at IS '文档最后更新时间';
-- 软删除时间；为空表示存活文档
COMMENT ON COLUMN documents.deleted_at IS '软删除时间；为空表示存活文档';
-- 文档语言区域标识（如 zh-CN），默认 zh-CN
COMMENT ON COLUMN documents.locale IS '文档语言区域标识（如 zh-CN），默认 zh-CN';
-- 多语言翻译组 ID，关联同一文档的不同语言版本，可为空
COMMENT ON COLUMN documents.translation_group_id IS '多语言翻译组 ID，关联同一文档的不同语言版本，可为空';
-- 文档编辑乐观锁版本号，每次保存递增，默认 1
COMMENT ON COLUMN documents.edit_version IS '文档编辑乐观锁版本号，每次保存递增，默认 1';

-- 备份记录表：追踪全量、单空间或恢复前快照备份的任务状态、校验和与统计信息
COMMENT ON TABLE backup_records IS '备份记录表：追踪全量、单空间、增量或恢复前快照备份的任务状态、校验和与统计信息';
-- 备份记录主键 UUID
COMMENT ON COLUMN backup_records.id IS '备份记录主键 UUID';
-- 备份类型：full（全量）、space（单空间）、pre_restore_snapshot（恢复前快照）、incremental（增量）
COMMENT ON COLUMN backup_records.backup_type IS '备份类型：full（全量）、space（单空间）、pre_restore_snapshot（恢复前快照）、incremental（增量）';
-- 单空间备份时的目标空间 ID；全量备份为空，空间删除时置空
COMMENT ON COLUMN backup_records.scope_space_id IS '单空间备份时的目标空间 ID；全量备份为空，空间删除时置空';
-- 触发方式：manual（手动）、scheduled（定时）、restore_import（恢复导入）
COMMENT ON COLUMN backup_records.trigger_mode IS '触发方式：manual（手动）、scheduled（定时）、restore_import（恢复导入）';
-- 备份任务状态：pending、running、ready、failed，默认 pending
COMMENT ON COLUMN backup_records.status IS '备份任务状态：pending、running、ready、failed，默认 pending';
-- 备份是否包含向量数据，默认 false
COMMENT ON COLUMN backup_records.include_vectors IS '备份是否包含向量数据，默认 false';
-- 备份文件是否加密，默认 false
COMMENT ON COLUMN backup_records.is_encrypted IS '备份文件是否加密，默认 false';
-- 生成备份时的数据库迁移版本号
COMMENT ON COLUMN backup_records.schema_version IS '生成备份时的数据库迁移版本号';
-- 存储目标类型，默认 local
COMMENT ON COLUMN backup_records.storage_target IS '存储目标类型，默认 local';
-- 备份文件存储键/路径，生成前可为空
COMMENT ON COLUMN backup_records.storage_key IS '备份文件存储键/路径，生成前可为空';
-- 备份文件大小（字节），默认 0
COMMENT ON COLUMN backup_records.size_bytes IS '备份文件大小（字节），默认 0';
-- 备份文件 SHA-256 校验和，可为空
COMMENT ON COLUMN backup_records.sha256_checksum IS '备份文件 SHA-256 校验和，可为空';
-- 备份内容统计信息 JSONB 对象，默认空对象
COMMENT ON COLUMN backup_records.stats IS '备份内容统计信息 JSONB 对象，默认空对象';
-- 备份失败错误信息，可为空
COMMENT ON COLUMN backup_records.error_message IS '备份失败错误信息，可为空';
-- 发起备份的用户 ID；系统任务可为空，用户删除时置空
COMMENT ON COLUMN backup_records.created_by IS '发起备份的用户 ID；系统任务可为空，用户删除时置空';
-- 备份任务创建时间
COMMENT ON COLUMN backup_records.created_at IS '备份任务创建时间';
-- 备份任务完成时间，未完成时为空
COMMENT ON COLUMN backup_records.completed_at IS '备份任务完成时间，未完成时为空';

-- AI 模型配置表：存储对话、向量化、重排、多模态视觉模型的连接与加密密钥信息
COMMENT ON TABLE ai_models IS 'AI 模型配置表：存储对话、向量化、重排、多模态视觉模型的连接与加密密钥信息';
-- 模型配置主键 UUID
COMMENT ON COLUMN ai_models.id IS '模型配置主键 UUID';
-- 模型显示名称
COMMENT ON COLUMN ai_models.name IS '模型显示名称';
-- 模型支持的用途类型列表（可同时包含 chat、embedding、rerank、vlm）
COMMENT ON COLUMN ai_models.model_types IS '模型支持的用途类型列表（可同时包含 chat、embedding、rerank、vlm）';
-- 该模型被设为默认项的用途类型列表（必须为 model_types 的子集）
COMMENT ON COLUMN ai_models.default_for IS '该模型被设为默认项的用途类型列表（必须为 model_types 的子集）';
-- 模型服务提供方标识
COMMENT ON COLUMN ai_models.provider IS '模型服务提供方标识';
-- 模型 API 基础地址 URL
COMMENT ON COLUMN ai_models.base_url IS '模型 API 基础地址 URL';
-- 上游模型标识名
COMMENT ON COLUMN ai_models.model_identifier IS '上游模型标识名';
-- 加密后的 API 密钥字节数据；本地免密模型可为空
COMMENT ON COLUMN ai_models.api_key_encrypted IS '加密后的 API 密钥字节数据；本地免密模型可为空';
-- 向量输出维度（仅 embedding 模型使用），可为空
COMMENT ON COLUMN ai_models.embedding_dim IS '向量输出维度（仅 embedding 模型使用），可为空';
-- 是否为本地部署模型，默认 false
COMMENT ON COLUMN ai_models.is_local IS '是否为本地部署模型，默认 false';
-- 模型额外配置参数 JSONB 对象，默认空对象
COMMENT ON COLUMN ai_models.extra_config IS '模型额外配置参数 JSONB 对象，默认空对象';
-- 配置创建时间
COMMENT ON COLUMN ai_models.created_at IS '配置创建时间';

-- 文档切片表：冗余权限与文档状态以加速混合检索（全文 + 三元组 + 向量）时的权限过滤
COMMENT ON TABLE document_chunks IS '文档切片表：冗余权限与文档状态以加速混合检索（全文 + 三元组 + 向量）时的权限过滤';
-- 切片主键 UUID
COMMENT ON COLUMN document_chunks.id IS '切片主键 UUID';
-- 所属文档 ID，文档删除时级联清理切片
COMMENT ON COLUMN document_chunks.document_id IS '所属文档 ID，文档删除时级联清理切片';
-- 冗余所属空间 ID
COMMENT ON COLUMN document_chunks.space_id IS '冗余所属空间 ID';
-- 冗余所属空间类型
COMMENT ON COLUMN document_chunks.space_type IS '冗余所属空间类型';
-- 冗余文档所有者用户 ID
COMMENT ON COLUMN document_chunks.doc_owner_id IS '冗余文档所有者用户 ID';
-- 冗余文档最终有效可见性
COMMENT ON COLUMN document_chunks.effective_vis IS '冗余文档最终有效可见性';
-- 冗余文档类型
COMMENT ON COLUMN document_chunks.doc_type IS '冗余文档类型';
-- 冗余文档状态
COMMENT ON COLUMN document_chunks.doc_status IS '冗余文档状态';
-- 冗余文档下次复审时间，可为空
COMMENT ON COLUMN document_chunks.doc_next_review_at IS '冗余文档下次复审时间，可为空';
-- 切片在原文档中的顺序序号（从 0 开始）
COMMENT ON COLUMN document_chunks.chunk_index IS '切片在原文档中的顺序序号（从 0 开始）';
-- 切片所属标题层级路径，默认空串
COMMENT ON COLUMN document_chunks.heading_path IS '切片所属标题层级路径，默认空串';
-- 切片文本内容
COMMENT ON COLUMN document_chunks.content IS '切片文本内容';
-- 切片内容类别：text、code、table、ocr_image、inbox，默认 text
COMMENT ON COLUMN document_chunks.chunk_kind IS '切片内容类别：text、code、table、ocr_image、inbox，默认 text';
-- 代码块语言标识（chunk_kind=code 时使用），可为空
COMMENT ON COLUMN document_chunks.code_lang IS '代码块语言标识（chunk_kind=code 时使用），可为空';
-- 切片估算 Token 数量，默认 0
COMMENT ON COLUMN document_chunks.token_count IS '切片估算 Token 数量，默认 0';
-- 存储型生成列：将 heading_path（权重 A）与 content（权重 B）合成 simple 配置的全文检索向量
COMMENT ON COLUMN document_chunks.search_tsv IS '存储型生成列：将 heading_path（权重 A）与 content（权重 B）合成 simple 配置的全文检索向量';
-- 生成该切片向量的 embedding 模型 ID，外键关联 ai_models.id
COMMENT ON COLUMN document_chunks.embedding_model_id IS '生成该切片向量的 embedding 模型 ID，外键关联 ai_models.id';
-- 实际向量维度（用于匹配对应的部分 HNSW 索引）
COMMENT ON COLUMN document_chunks.embedding_dim IS '实际向量维度（用于匹配对应的部分 HNSW 索引）';
-- 文档切片向量数据（未限定维度以兼容多模型）
COMMENT ON COLUMN document_chunks.embedding IS '文档切片向量数据（未限定维度以兼容多模型）';
-- 切片记录创建时间
COMMENT ON COLUMN document_chunks.created_at IS '切片记录创建时间';

-- AI 问答会话表：记录会话归属、检索范围过滤条件及回答模式
COMMENT ON TABLE qa_conversations IS 'AI 问答会话表：记录会话归属、检索范围过滤条件及回答模式';
-- 会话主键 UUID
COMMENT ON COLUMN qa_conversations.id IS '会话主键 UUID';
-- 发起会话的用户 ID；用户删除时置空以保留匿名历史
COMMENT ON COLUMN qa_conversations.user_id IS '发起会话的用户 ID；用户删除时置空以保留匿名历史';
-- 会话标题，可为空
COMMENT ON COLUMN qa_conversations.title IS '会话标题，可为空';
-- 问答检索范围过滤条件 JSONB 对象，默认空对象
COMMENT ON COLUMN qa_conversations.scope_filter IS '问答检索范围过滤条件 JSONB 对象，默认空对象';
-- 问答模式：standard（标准）、deep_synthesis（深度综合），默认 standard
COMMENT ON COLUMN qa_conversations.mode IS '问答模式：standard（标准）、deep_synthesis（深度综合），默认 standard';
-- 会话创建时间
COMMENT ON COLUMN qa_conversations.created_at IS '会话创建时间';

-- AI 问答消息表：存储用户提问与助手回答、引用溯源、RAG 调试轨迹、反馈与 Token 指标
COMMENT ON TABLE qa_messages IS 'AI 问答消息表：存储用户提问与助手回答、引用溯源、RAG 调试轨迹、反馈与 Token 指标';
-- 消息主键 UUID
COMMENT ON COLUMN qa_messages.id IS '消息主键 UUID';
-- 所属会话 ID，会话删除时级联删除消息
COMMENT ON COLUMN qa_messages.conversation_id IS '所属会话 ID，会话删除时级联删除消息';
-- 消息角色：user（用户）、assistant（助手）
COMMENT ON COLUMN qa_messages.role IS '消息角色：user（用户）、assistant（助手）';
-- 消息 Markdown 正文
COMMENT ON COLUMN qa_messages.content_md IS '消息 Markdown 正文';
-- 引用来源切片列表 JSONB 数组，默认空数组
COMMENT ON COLUMN qa_messages.citations IS '引用来源切片列表 JSONB 数组，默认空数组';
-- RAG 检索与重排调试追踪信息 JSONB，可为空
COMMENT ON COLUMN qa_messages.rag_debug_trace IS 'RAG 检索与重排调试追踪信息 JSONB，可为空';
-- 是否判定为知识库无答案/拒答，默认 false
COMMENT ON COLUMN qa_messages.is_no_answer IS '是否判定为知识库无答案/拒答，默认 false';
-- 用户反馈：up（赞）、down（踩），未反馈时为空
COMMENT ON COLUMN qa_messages.feedback IS '用户反馈：up（赞）、down（踩），未反馈时为空';
-- 用户反馈补充说明，可为空
COMMENT ON COLUMN qa_messages.feedback_note IS '用户反馈补充说明，可为空';
-- 生成回答所用的模型 ID，外键关联 ai_models.id，可为空
COMMENT ON COLUMN qa_messages.model_id IS '生成回答所用的模型 ID，外键关联 ai_models.id，可为空';
-- 输入提示词 Token 数，默认 0
COMMENT ON COLUMN qa_messages.prompt_tokens IS '输入提示词 Token 数，默认 0';
-- 补全输出 Token 数，默认 0
COMMENT ON COLUMN qa_messages.completion_tokens IS '补全输出 Token 数，默认 0';
-- 首字响应耗时（毫秒），可为空
COMMENT ON COLUMN qa_messages.ttft_ms IS '首字响应耗时（毫秒），可为空';
-- 消息创建时间
COMMENT ON COLUMN qa_messages.created_at IS '消息创建时间';

-- 学习路线图表：管理路线图归属、可见性、默认视图及 Fork 血缘
COMMENT ON TABLE roadmaps IS '学习路线图表：管理路线图归属、可见性、默认视图及 Fork 血缘';
-- 路线图主键 UUID
COMMENT ON COLUMN roadmaps.id IS '路线图主键 UUID';
-- 所属空间 ID，空间删除时级联删除路线图
COMMENT ON COLUMN roadmaps.space_id IS '所属空间 ID，空间删除时级联删除路线图';
-- 路线图所有者用户 ID，外键关联 users.id
COMMENT ON COLUMN roadmaps.owner_id IS '路线图所有者用户 ID，外键关联 users.id';
-- 路线图标题
COMMENT ON COLUMN roadmaps.title IS '路线图标题';
-- 路线图描述，可为空
COMMENT ON COLUMN roadmaps.description IS '路线图描述，可为空';
-- 路线图可见性覆盖：private、internal、link、public；为空表示继承空间
COMMENT ON COLUMN roadmaps.visibility IS '路线图可见性覆盖：private、internal、link、public；为空表示继承空间';
-- 默认展示视图：list（列表）、timeline（时间线）、graph（图谱），默认 list
COMMENT ON COLUMN roadmaps.default_view IS '默认展示视图：list（列表）、timeline（时间线）、graph（图谱），默认 list';
-- 若从其他路线图复制而来，记录源路线图 ID；源删除时置空
COMMENT ON COLUMN roadmaps.forked_from_id IS '若从其他路线图复制而来，记录源路线图 ID；源删除时置空';
-- 是否对团队共享，默认 false
COMMENT ON COLUMN roadmaps.is_team_shared IS '是否对团队共享，默认 false';
-- 路线图创建时间
COMMENT ON COLUMN roadmaps.created_at IS '路线图创建时间';
-- 路线图最后更新时间
COMMENT ON COLUMN roadmaps.updated_at IS '路线图最后更新时间';

-- 学习路线图阶段表：按顺序组织路线图下的学习阶段
COMMENT ON TABLE roadmap_stages IS '学习路线图阶段表：按顺序组织路线图下的学习阶段';
-- 阶段主键 UUID
COMMENT ON COLUMN roadmap_stages.id IS '阶段主键 UUID';
-- 所属路线图 ID，路线图删除时级联删除阶段
COMMENT ON COLUMN roadmap_stages.roadmap_id IS '所属路线图 ID，路线图删除时级联删除阶段';
-- 阶段标题
COMMENT ON COLUMN roadmap_stages.title IS '阶段标题';
-- 阶段描述，可为空
COMMENT ON COLUMN roadmap_stages.description IS '阶段描述，可为空';
-- 阶段排序权重，默认 0
COMMENT ON COLUMN roadmap_stages.sort_order IS '阶段排序权重，默认 0';
-- 阶段预计学习耗时（小时，最多 4 位整数 + 1 位小数），可为空
COMMENT ON COLUMN roadmap_stages.estimated_hours IS '阶段预计学习耗时（小时，最多 4 位整数 + 1 位小数），可为空';

-- 学习路线图节点表：定义学习知识点、前置依赖、关联文档、外部资源及拓扑坐标
COMMENT ON TABLE roadmap_nodes IS '学习路线图节点表：定义学习知识点、前置依赖、关联文档、外部资源及拓扑坐标';
-- 节点主键 UUID
COMMENT ON COLUMN roadmap_nodes.id IS '节点主键 UUID';
-- 所属路线图 ID，路线图删除时级联删除节点
COMMENT ON COLUMN roadmap_nodes.roadmap_id IS '所属路线图 ID，路线图删除时级联删除节点';
-- 所属阶段 ID；阶段删除时置空以保留节点
COMMENT ON COLUMN roadmap_nodes.stage_id IS '所属阶段 ID；阶段删除时置空以保留节点';
-- 节点标题
COMMENT ON COLUMN roadmap_nodes.title IS '节点标题';
-- 节点学习目标 Markdown 描述，可为空
COMMENT ON COLUMN roadmap_nodes.goal_md IS '节点学习目标 Markdown 描述，可为空';
-- 节点难度/类型：required（必修）、advanced（进阶）、project（实战）、source_code（源码），默认 required
COMMENT ON COLUMN roadmap_nodes.difficulty IS '节点难度/类型：required（必修）、advanced（进阶）、project（实战）、source_code（源码），默认 required';
-- 节点预计耗时（小时），可为空
COMMENT ON COLUMN roadmap_nodes.estimated_hours IS '节点预计耗时（小时），可为空';
-- 节点排序权重，默认 0
COMMENT ON COLUMN roadmap_nodes.sort_order IS '节点排序权重，默认 0';
-- 前置依赖节点 ID 数组，默认空数组
COMMENT ON COLUMN roadmap_nodes.prerequisite_ids IS '前置依赖节点 ID 数组，默认空数组';
-- 关联的知识库文档 ID 数组，默认空数组
COMMENT ON COLUMN roadmap_nodes.linked_doc_ids IS '关联的知识库文档 ID 数组，默认空数组';
-- 外部学习资源列表 JSONB 数组，默认空数组
COMMENT ON COLUMN roadmap_nodes.external_resources IS '外部学习资源列表 JSONB 数组，默认空数组';
-- 图谱视图下的节点坐标信息 JSONB，可为空
COMMENT ON COLUMN roadmap_nodes.graph_pos IS '图谱视图下的节点坐标信息 JSONB，可为空';

-- 用户节点学习进度表：记录每个用户在路线图各节点上的掌握状态、耗时及下次复习时间
COMMENT ON TABLE user_node_progress IS '用户节点学习进度表：记录每个用户在路线图各节点上的掌握状态、耗时及下次复习时间';
-- 用户 ID，用户删除时级联删除进度
COMMENT ON COLUMN user_node_progress.user_id IS '用户 ID，用户删除时级联删除进度';
-- 所属路线图 ID，路线图删除时级联删除进度
COMMENT ON COLUMN user_node_progress.roadmap_id IS '所属路线图 ID，路线图删除时级联删除进度';
-- 目标节点 ID，节点删除时级联删除进度
COMMENT ON COLUMN user_node_progress.node_id IS '目标节点 ID，节点删除时级联删除进度';
-- 学习状态：todo（未开始）、learning（学习中）、mastered（已掌握）、review（待复习），默认 todo
COMMENT ON COLUMN user_node_progress.status IS '学习状态：todo（未开始）、learning（学习中）、mastered（已掌握）、review（待复习），默认 todo';
-- 累计学习时长（分钟），默认 0
COMMENT ON COLUMN user_node_progress.spent_minutes IS '累计学习时长（分钟），默认 0';
-- 下次计划复习时间，可为空
COMMENT ON COLUMN user_node_progress.next_review_at IS '下次计划复习时间，可为空';
-- 进度最后更新时间
COMMENT ON COLUMN user_node_progress.updated_at IS '进度最后更新时间';
-- 复习阶段序号（用于间隔重复调度计算），默认 0
COMMENT ON COLUMN user_node_progress.review_stage IS '复习阶段序号（用于间隔重复调度计算），默认 0';

-- 学习打卡记录表：保存每日学习时长、产出链接、心得反思、晋升文档及来源渠道
COMMENT ON TABLE learning_checkins IS '学习打卡记录表：保存每日学习时长、产出链接、心得反思、晋升文档及来源渠道';
-- 打卡记录主键 UUID
COMMENT ON COLUMN learning_checkins.id IS '打卡记录主键 UUID';
-- 打卡用户 ID，用户删除时级联删除打卡记录
COMMENT ON COLUMN learning_checkins.user_id IS '打卡用户 ID，用户删除时级联删除打卡记录';
-- 关联路线图 ID，路线图删除时置空
COMMENT ON COLUMN learning_checkins.roadmap_id IS '关联路线图 ID，路线图删除时置空';
-- 关联节点 ID，节点删除时置空
COMMENT ON COLUMN learning_checkins.node_id IS '关联节点 ID，节点删除时置空';
-- 打卡日期，默认当前日期
COMMENT ON COLUMN learning_checkins.checkin_date IS '打卡日期，默认当前日期';
-- 本次学习时长（分钟），默认 0
COMMENT ON COLUMN learning_checkins.duration_minutes IS '本次学习时长（分钟），默认 0';
-- 学习产出物链接列表 JSONB 数组，默认空数组
COMMENT ON COLUMN learning_checkins.artifact_urls IS '学习产出物链接列表 JSONB 数组，默认空数组';
-- 学习心得与反思 Markdown 内容，默认空串
COMMENT ON COLUMN learning_checkins.reflection_md IS '学习心得与反思 Markdown 内容，默认空串';
-- 沉淀/晋升为知识库文档后的目标文档 ID；文档删除时置空
COMMENT ON COLUMN learning_checkins.promoted_doc_id IS '沉淀/晋升为知识库文档后的目标文档 ID；文档删除时置空';
-- 是否为补卡记录，默认 false
COMMENT ON COLUMN learning_checkins.is_makeup IS '是否为补卡记录，默认 false';
-- 打卡来源渠道：web、pwa、cli、mcp、bot，默认 web
COMMENT ON COLUMN learning_checkins.source_channel IS '打卡来源渠道：web、pwa、cli、mcp、bot，默认 web';
-- 打卡记录创建时间
COMMENT ON COLUMN learning_checkins.created_at IS '打卡记录创建时间';
-- 打卡记录可见性：private（仅自己可见）、roadmap（路线图内可见），默认 private
COMMENT ON COLUMN learning_checkins.visibility IS '打卡记录可见性：private（仅自己可见）、roadmap（路线图内可见），默认 private';

-- 用户注册邀请表：保存一次性邀请令牌哈希、预设角色及使用状态
COMMENT ON TABLE user_invites IS '用户注册邀请表：保存一次性邀请令牌哈希、预设角色及使用状态';
-- 邀请记录主键 UUID
COMMENT ON COLUMN user_invites.id IS '邀请记录主键 UUID';
-- 邀请令牌哈希，全局唯一
COMMENT ON COLUMN user_invites.token_hash IS '邀请令牌哈希，全局唯一';
-- 邀请令牌明文前缀（用于管理列表展示识别）
COMMENT ON COLUMN user_invites.token_prefix IS '邀请令牌明文前缀（用于管理列表展示识别）';
-- 被邀请人注册后的角色：member 或 viewer
COMMENT ON COLUMN user_invites.role IS '被邀请人注册后的角色：member 或 viewer';
-- 创建该邀请的管理员/用户 ID，外键关联 users.id
COMMENT ON COLUMN user_invites.created_by IS '创建该邀请的管理员/用户 ID，外键关联 users.id';
-- 邀请过期时间
COMMENT ON COLUMN user_invites.expires_at IS '邀请过期时间';
-- 邀请核销时间；为空表示未使用
COMMENT ON COLUMN user_invites.consumed_at IS '邀请核销时间；为空表示未使用';
-- 核销该邀请的新注册用户 ID，可为空
COMMENT ON COLUMN user_invites.consumed_by IS '核销该邀请的新注册用户 ID，可为空';
-- 邀请创建时间
COMMENT ON COLUMN user_invites.created_at IS '邀请创建时间';

-- 附件元数据表：记录上传至空间或文档的文件存储信息
COMMENT ON TABLE attachments IS '附件元数据表：记录上传至空间或文档的文件存储信息';
-- 附件主键 UUID，默认通过 pgcrypto 随机生成
COMMENT ON COLUMN attachments.id IS '附件主键 UUID，默认通过 pgcrypto 随机生成';
-- 所属空间 ID，空间删除时级联删除附件记录
COMMENT ON COLUMN attachments.space_id IS '所属空间 ID，空间删除时级联删除附件记录';
-- 关联文档 ID，允许为空；文档删除时置空以保留空间级附件记录
COMMENT ON COLUMN attachments.document_id IS '关联文档 ID，允许为空；文档删除时置空以保留空间级附件记录';
-- 原始文件名
COMMENT ON COLUMN attachments.filename IS '原始文件名';
-- 文件 MIME 类型
COMMENT ON COLUMN attachments.content_type IS '文件 MIME 类型';
-- 文件大小，单位为字节
COMMENT ON COLUMN attachments.size_bytes IS '文件大小，单位为字节';
-- 对象存储或本地存储中的唯一键，全局唯一
COMMENT ON COLUMN attachments.storage_key IS '对象存储或本地存储中的唯一键，全局唯一';
-- 上传者用户 ID，外键关联 users.id
COMMENT ON COLUMN attachments.created_by IS '上传者用户 ID，外键关联 users.id';
-- 附件记录创建时间
COMMENT ON COLUMN attachments.created_at IS '附件记录创建时间';

-- 文档修订历史表：保存每次变更的版本快照与变更说明
COMMENT ON TABLE document_revisions IS '文档修订历史表：保存每次变更的版本快照与变更说明';
-- 修订版本主键 UUID
COMMENT ON COLUMN document_revisions.id IS '修订版本主键 UUID';
-- 所属文档 ID，文档删除时级联删除历史版本
COMMENT ON COLUMN document_revisions.document_id IS '所属文档 ID，文档删除时级联删除历史版本';
-- 文档内递增版本号
COMMENT ON COLUMN document_revisions.version_no IS '文档内递增版本号';
-- 该版本快照的文档标题
COMMENT ON COLUMN document_revisions.title IS '该版本快照的文档标题';
-- 该版本快照的 Markdown 正文
COMMENT ON COLUMN document_revisions.content_md IS '该版本快照的 Markdown 正文';
-- 该版本快照的 Frontmatter 元数据，默认空 JSON 对象
COMMENT ON COLUMN document_revisions.frontmatter IS '该版本快照的 Frontmatter 元数据，默认空 JSON 对象';
-- 版本变更说明，可为空
COMMENT ON COLUMN document_revisions.change_note IS '版本变更说明，可为空';
-- 提交该版本的用户 ID，外键关联 users.id
COMMENT ON COLUMN document_revisions.created_by IS '提交该版本的用户 ID，外键关联 users.id';
-- 修订版本创建时间
COMMENT ON COLUMN document_revisions.created_at IS '修订版本创建时间';

-- 文档双链关系表：记录文档间的引用指向与锚点文本
COMMENT ON TABLE document_links IS '文档双链关系表：记录文档间的引用指向与锚点文本';
-- 源文档 ID，源文档删除时级联清理链接
COMMENT ON COLUMN document_links.source_doc_id IS '源文档 ID，源文档删除时级联清理链接';
-- 目标文档 ID，目标文档删除时级联清理链接
COMMENT ON COLUMN document_links.target_doc_id IS '目标文档 ID，目标文档删除时级联清理链接';
-- 引用处的锚点文本，可为空
COMMENT ON COLUMN document_links.anchor_text IS '引用处的锚点文本，可为空';

-- 文档评论表：支持行内引用批注、嵌套回复、@提及与解决状态
COMMENT ON TABLE document_comments IS '文档评论表：支持行内引用批注、嵌套回复、@提及与解决状态';
-- 评论主键 UUID
COMMENT ON COLUMN document_comments.id IS '评论主键 UUID';
-- 所属文档 ID，文档删除时级联删除评论
COMMENT ON COLUMN document_comments.document_id IS '所属文档 ID，文档删除时级联删除评论';
-- 父评论 ID（用于线程回复）；顶层评论为空，父评论删除时级联删除子回复
COMMENT ON COLUMN document_comments.parent_comment_id IS '父评论 ID（用于线程回复）；顶层评论为空，父评论删除时级联删除子回复';
-- 评论作者用户 ID，外键关联 users.id
COMMENT ON COLUMN document_comments.author_id IS '评论作者用户 ID，外键关联 users.id';
-- 批注所引用的原文片段，可为空
COMMENT ON COLUMN document_comments.quote_text IS '批注所引用的原文片段，可为空';
-- 批注锚点位置元数据 JSONB，可为空
COMMENT ON COLUMN document_comments.anchor_meta IS '批注锚点位置元数据 JSONB，可为空';
-- 评论 Markdown 正文
COMMENT ON COLUMN document_comments.body_md IS '评论 Markdown 正文';
-- 被 @提及的用户 ID 数组，默认空数组
COMMENT ON COLUMN document_comments.mentioned_users IS '被 @提及的用户 ID 数组，默认空数组';
-- 标记已解决的操作人用户 ID，未解决时为空
COMMENT ON COLUMN document_comments.resolved_by IS '标记已解决的操作人用户 ID，未解决时为空';
-- 标记已解决的时间，未解决时为空
COMMENT ON COLUMN document_comments.resolved_at IS '标记已解决的时间，未解决时为空';
-- 评论创建时间
COMMENT ON COLUMN document_comments.created_at IS '评论创建时间';

-- 文档模板表：存储全局或空间级的可复用文档模板
COMMENT ON TABLE document_templates IS '文档模板表：存储全局或空间级的可复用文档模板';
-- 模板主键 UUID
COMMENT ON COLUMN document_templates.id IS '模板主键 UUID';
-- 所属空间 ID；为空表示跨空间模板，空间删除时级联删除
COMMENT ON COLUMN document_templates.space_id IS '所属空间 ID；为空表示跨空间模板，空间删除时级联删除';
-- 模板所有者用户 ID，外键关联 users.id
COMMENT ON COLUMN document_templates.owner_id IS '模板所有者用户 ID，外键关联 users.id';
-- 模板名称
COMMENT ON COLUMN document_templates.name IS '模板名称';
-- 模板对应的文档类型
COMMENT ON COLUMN document_templates.doc_type IS '模板对应的文档类型';
-- 模板 Markdown 内容
COMMENT ON COLUMN document_templates.content_md IS '模板 Markdown 内容';
-- 模板默认 Frontmatter 元数据，默认空 JSON 对象
COMMENT ON COLUMN document_templates.frontmatter IS '模板默认 Frontmatter 元数据，默认空 JSON 对象';
-- 模板创建时间
COMMENT ON COLUMN document_templates.created_at IS '模板创建时间';

-- 个人收件箱/灵感速记表：记录临时笔记、附件、OCR 文本及归档去向
COMMENT ON TABLE inbox_items IS '个人收件箱/灵感速记表：记录临时笔记、附件、OCR 文本及归档去向';
-- 条目主键 UUID
COMMENT ON COLUMN inbox_items.id IS '条目主键 UUID';
-- 所属用户 ID，用户删除时级联删除收件箱条目
COMMENT ON COLUMN inbox_items.user_id IS '所属用户 ID，用户删除时级联删除收件箱条目';
-- 条目 Markdown 内容
COMMENT ON COLUMN inbox_items.content_md IS '条目 Markdown 内容';
-- 标签数组，默认空数组
COMMENT ON COLUMN inbox_items.tags IS '标签数组，默认空数组';
-- 附加文件元数据 JSONB 数组，默认空数组
COMMENT ON COLUMN inbox_items.attachments IS '附加文件元数据 JSONB 数组，默认空数组';
-- 从图片/附件提取的 OCR 文本，可为空
COMMENT ON COLUMN inbox_items.ocr_text IS '从图片/附件提取的 OCR 文本，可为空';
-- 归档转存后的文档 ID；文档删除时置空
COMMENT ON COLUMN inbox_items.archived_doc_id IS '归档转存后的文档 ID；文档删除时置空';
-- 归档时间；未归档时为空
COMMENT ON COLUMN inbox_items.archived_at IS '归档时间；未归档时为空';
-- 条目创建时间
COMMENT ON COLUMN inbox_items.created_at IS '条目创建时间';

-- 代码与命令片段表：存储支持变量占位符的常用命令模板及复用次数
COMMENT ON TABLE code_snippets IS '代码与命令片段表：存储支持变量占位符的常用命令模板及复用次数';
-- 片段主键 UUID
COMMENT ON COLUMN code_snippets.id IS '片段主键 UUID';
-- 所属空间 ID，空间删除时级联删除片段
COMMENT ON COLUMN code_snippets.space_id IS '所属空间 ID，空间删除时级联删除片段';
-- 片段所有者用户 ID，外键关联 users.id
COMMENT ON COLUMN code_snippets.owner_id IS '片段所有者用户 ID，外键关联 users.id';
-- 片段标题
COMMENT ON COLUMN code_snippets.title IS '片段标题';
-- 片段用途说明，可为空
COMMENT ON COLUMN code_snippets.description IS '片段用途说明，可为空';
-- 语言标识，默认 bash
COMMENT ON COLUMN code_snippets.language IS '语言标识，默认 bash';
-- 分类标签，可为空
COMMENT ON COLUMN code_snippets.category IS '分类标签，可为空';
-- 命令或代码模板正文
COMMENT ON COLUMN code_snippets.command_template IS '命令或代码模板正文';
-- 模板变量定义 JSONB 数组，默认空数组
COMMENT ON COLUMN code_snippets.variables_schema IS '模板变量定义 JSONB 数组，默认空数组';
-- 片段标签数组，默认空数组
COMMENT ON COLUMN code_snippets.tags IS '片段标签数组，默认空数组';
-- 累计使用/复制次数，默认 0
COMMENT ON COLUMN code_snippets.use_count IS '累计使用/复制次数，默认 0';
-- 片段创建时间
COMMENT ON COLUMN code_snippets.created_at IS '片段创建时间';
-- 片段最后更新时间
COMMENT ON COLUMN code_snippets.updated_at IS '片段最后更新时间';

-- 媒体资源表：管理图片/文件等资产的存储键与文本提取状态
COMMENT ON TABLE media_assets IS '媒体资源表：管理图片/文件等资产的存储键与文本提取状态';
-- 媒体资产主键 UUID
COMMENT ON COLUMN media_assets.id IS '媒体资产主键 UUID';
-- 所属空间 ID，可为空；空间删除时置空以保留记录
COMMENT ON COLUMN media_assets.space_id IS '所属空间 ID，可为空；空间删除时置空以保留记录';
-- 上传者用户 ID，外键关联 users.id
COMMENT ON COLUMN media_assets.uploader_id IS '上传者用户 ID，外键关联 users.id';
-- 存储唯一键，全局唯一
COMMENT ON COLUMN media_assets.storage_key IS '存储唯一键，全局唯一';
-- 资源 MIME 类型
COMMENT ON COLUMN media_assets.mime_type IS '资源 MIME 类型';
-- 资源大小（字节）
COMMENT ON COLUMN media_assets.size_bytes IS '资源大小（字节）';
-- 提取出的文本内容（如 OCR 结果），可为空
COMMENT ON COLUMN media_assets.extracted_text IS '提取出的文本内容（如 OCR 结果），可为空';
-- 文本提取状态：skipped、pending、ready、failed，默认 skipped
COMMENT ON COLUMN media_assets.extract_status IS '文本提取状态：skipped、pending、ready、failed，默认 skipped';
-- 媒体资源创建时间
COMMENT ON COLUMN media_assets.created_at IS '媒体资源创建时间';

-- Git 仓库同步配置表：维护与 GitHub/GitLab/Gitea 仓库的拉取/双向同步及认证信息
COMMENT ON TABLE git_sync_repos IS 'Git 仓库同步配置表：维护与 GitHub/GitLab/Gitea 仓库的拉取/双向同步及认证信息';
-- 同步仓库配置主键 UUID
COMMENT ON COLUMN git_sync_repos.id IS '同步仓库配置主键 UUID';
-- 绑定的空间 ID，空间删除时级联删除配置
COMMENT ON COLUMN git_sync_repos.space_id IS '绑定的空间 ID，空间删除时级联删除配置';
-- Git 平台类型：github、gitlab、gitea
COMMENT ON COLUMN git_sync_repos.provider IS 'Git 平台类型：github、gitlab、gitea';
-- 远程仓库地址 URL
COMMENT ON COLUMN git_sync_repos.repo_url IS '远程仓库地址 URL';
-- 同步目标分支，默认 main
COMMENT ON COLUMN git_sync_repos.branch IS '同步目标分支，默认 main';
-- 仓库内文档子目录路径，默认根目录 /
COMMENT ON COLUMN git_sync_repos.docs_subpath IS '仓库内文档子目录路径，默认根目录 /';
-- 加密后的仓库访问令牌字节数据；公开仓库可为空
COMMENT ON COLUMN git_sync_repos.auth_token_encrypted IS '加密后的仓库访问令牌字节数据；公开仓库可为空';
-- Webhook 密钥哈希（兼容既有验签方式）
COMMENT ON COLUMN git_sync_repos.webhook_secret_hash IS 'Webhook 密钥哈希（兼容既有验签方式）';
-- 同步模式：pull_only（仅拉取）、bidirectional（双向同步），默认 pull_only
COMMENT ON COLUMN git_sync_repos.sync_mode IS '同步模式：pull_only（仅拉取）、bidirectional（双向同步），默认 pull_only';
-- 最近一次成功同步的提交 SHA，可为空
COMMENT ON COLUMN git_sync_repos.last_commit_sha IS '最近一次成功同步的提交 SHA，可为空';
-- 最近一次同步完成时间，可为空
COMMENT ON COLUMN git_sync_repos.last_synced_at IS '最近一次同步完成时间，可为空';
-- 当前同步状态标识，默认 idle
COMMENT ON COLUMN git_sync_repos.sync_status IS '当前同步状态标识，默认 idle';
-- 配置创建者用户 ID，外键关联 users.id
COMMENT ON COLUMN git_sync_repos.created_by IS '配置创建者用户 ID，外键关联 users.id';
-- 加密后的 Webhook 签名密钥字节数据，可为空
COMMENT ON COLUMN git_sync_repos.webhook_secret_encrypted IS '加密后的 Webhook 签名密钥字节数据，可为空';

-- 文档需求工单表：收集来自用户或无答案 QA 的待补文档请求及认领/投票状态
COMMENT ON TABLE doc_requests IS '文档需求工单表：收集来自用户或无答案 QA 的待补文档请求及认领/投票状态';
-- 需求记录主键 UUID
COMMENT ON COLUMN doc_requests.id IS '需求记录主键 UUID';
-- 所属空间 ID，空间删除时级联删除需求
COMMENT ON COLUMN doc_requests.space_id IS '所属空间 ID，空间删除时级联删除需求';
-- 需求标题
COMMENT ON COLUMN doc_requests.title IS '需求标题';
-- 需求详细描述，可为空
COMMENT ON COLUMN doc_requests.description IS '需求详细描述，可为空';
-- 来源 AI 问答消息 ID（若由无答案问答触发）；消息删除时置空
COMMENT ON COLUMN doc_requests.source_qa_message_id IS '来源 AI 问答消息 ID（若由无答案问答触发）；消息删除时置空';
-- 需求发起人用户 ID，外键关联 users.id
COMMENT ON COLUMN doc_requests.requester_id IS '需求发起人用户 ID，外键关联 users.id';
-- 认领/指派负责人用户 ID，可为空
COMMENT ON COLUMN doc_requests.assignee_id IS '认领/指派负责人用户 ID，可为空';
-- 需求状态：open、claimed、resolved、closed，默认 open
COMMENT ON COLUMN doc_requests.status IS '需求状态：open、claimed、resolved、closed，默认 open';
-- 附议/投票用户 ID 数组，默认空数组
COMMENT ON COLUMN doc_requests.upvote_user_ids IS '附议/投票用户 ID 数组，默认空数组';
-- 用于满足该需求的落地文档 ID；文档删除时置空
COMMENT ON COLUMN doc_requests.resolved_doc_id IS '用于满足该需求的落地文档 ID；文档删除时置空';
-- 需求创建时间
COMMENT ON COLUMN doc_requests.created_at IS '需求创建时间';
-- 需求最后更新时间
COMMENT ON COLUMN doc_requests.updated_at IS '需求最后更新时间';

-- 系统配置表：以键名索引存储 JSONB 格式的全局配置项
COMMENT ON TABLE system_settings IS '系统配置表：以键名索引存储 JSONB 格式的全局配置项';
-- 配置项唯一键名，作为主键
COMMENT ON COLUMN system_settings.key IS '配置项唯一键名，作为主键';
-- 配置项内容，JSONB 对象，默认空对象
COMMENT ON COLUMN system_settings.value IS '配置项内容，JSONB 对象，默认空对象';
-- 配置项最后更新时间
COMMENT ON COLUMN system_settings.updated_at IS '配置项最后更新时间';

-- 路线图节点自测题表：保存用户针对某个路线图节点生成的自测题内容及模型用量
COMMENT ON TABLE roadmap_node_quizzes IS '路线图节点自测题表：保存用户针对某个路线图节点生成的自测题内容及模型用量';
-- 自测题记录主键 UUID
COMMENT ON COLUMN roadmap_node_quizzes.id IS '自测题记录主键 UUID';
-- 所属学习路线图 ID，路线图删除时级联删除
COMMENT ON COLUMN roadmap_node_quizzes.roadmap_id IS '所属学习路线图 ID，路线图删除时级联删除';
-- 所属路线图节点 ID，节点删除时级联删除
COMMENT ON COLUMN roadmap_node_quizzes.node_id IS '所属路线图节点 ID，节点删除时级联删除';
-- 生成/归属用户 ID，用户删除时级联删除
COMMENT ON COLUMN roadmap_node_quizzes.user_id IS '生成/归属用户 ID，用户删除时级联删除';
-- 自测题 Markdown 正文
COMMENT ON COLUMN roadmap_node_quizzes.content_md IS '自测题 Markdown 正文';
-- 生成该自测题所用的模型名称，默认空串
COMMENT ON COLUMN roadmap_node_quizzes.model_name IS '生成该自测题所用的模型名称，默认空串';
-- 本次生成的输入提示词 Token 数，默认 0
COMMENT ON COLUMN roadmap_node_quizzes.prompt_tokens IS '本次生成的输入提示词 Token 数，默认 0';
-- 本次生成的补全输出 Token 数，默认 0
COMMENT ON COLUMN roadmap_node_quizzes.completion_tokens IS '本次生成的补全输出 Token 数，默认 0';
-- 自测题记录创建时间
COMMENT ON COLUMN roadmap_node_quizzes.created_at IS '自测题记录创建时间';
-- 自测题可见性：private（仅自己可见）、roadmap（路线图内可见），默认 private
COMMENT ON COLUMN roadmap_node_quizzes.visibility IS '自测题可见性：private（仅自己可见）、roadmap（路线图内可见），默认 private';

-- 审计日志表：记录用户或系统的关键操作、目标资源、执行结果及请求上下文
COMMENT ON TABLE audit_logs IS '审计日志表：记录用户或系统的关键操作、目标资源、执行结果及请求上下文';
-- 审计日志主键 UUID
COMMENT ON COLUMN audit_logs.id IS '审计日志主键 UUID';
-- 操作者用户 ID；用户删除时置空以保留历史审计记录
COMMENT ON COLUMN audit_logs.actor_id IS '操作者用户 ID；用户删除时置空以保留历史审计记录';
-- 操作者名称快照，默认空串
COMMENT ON COLUMN audit_logs.actor_name IS '操作者名称快照，默认空串';
-- 操作者角色快照，默认空串
COMMENT ON COLUMN audit_logs.actor_role IS '操作者角色快照，默认空串';
-- 具体操作动作标识
COMMENT ON COLUMN audit_logs.action IS '具体操作动作标识';
-- 操作分类标识
COMMENT ON COLUMN audit_logs.category IS '操作分类标识';
-- 被操作资源类型，默认空串
COMMENT ON COLUMN audit_logs.resource_type IS '被操作资源类型，默认空串';
-- 被操作资源 ID（文本格式，兼容多种标识类型），默认空串
COMMENT ON COLUMN audit_logs.resource_id IS '被操作资源 ID（文本格式，兼容多种标识类型），默认空串';
-- 被操作资源名称快照，默认空串
COMMENT ON COLUMN audit_logs.resource_name IS '被操作资源名称快照，默认空串';
-- 执行结果：success（成功）、failure（失败）、denied（拒绝），默认 success
COMMENT ON COLUMN audit_logs.outcome IS '执行结果：success（成功）、failure（失败）、denied（拒绝），默认 success';
-- 请求来源 IP 地址，默认空串
COMMENT ON COLUMN audit_logs.ip_address IS '请求来源 IP 地址，默认空串';
-- 请求 User-Agent 字符串，默认空串
COMMENT ON COLUMN audit_logs.user_agent IS '请求 User-Agent 字符串，默认空串';
-- 请求追踪 ID，默认空串
COMMENT ON COLUMN audit_logs.request_id IS '请求追踪 ID，默认空串';
-- 审计事件摘要说明，默认空串
COMMENT ON COLUMN audit_logs.summary IS '审计事件摘要说明，默认空串';
-- 审计事件结构化扩展详情，默认空 JSON 对象
COMMENT ON COLUMN audit_logs.details IS '审计事件结构化扩展详情，默认空 JSON 对象';
-- 审计日志记录时间
COMMENT ON COLUMN audit_logs.created_at IS '审计日志记录时间';

-- 学习路线图笔记表：存储路线图整体或特定节点下的学习笔记
COMMENT ON TABLE roadmap_notes IS '学习路线图笔记表：存储路线图整体或特定节点下的学习笔记';
-- 笔记主键 UUID
COMMENT ON COLUMN roadmap_notes.id IS '笔记主键 UUID';
-- 所属学习路线图 ID，路线图删除时级联删除
COMMENT ON COLUMN roadmap_notes.roadmap_id IS '所属学习路线图 ID，路线图删除时级联删除';
-- 关联的路线图节点 ID，可为空；节点删除时置空以保留路线图级笔记
COMMENT ON COLUMN roadmap_notes.node_id IS '关联的路线图节点 ID，可为空；节点删除时置空以保留路线图级笔记';
-- 笔记作者用户 ID，用户删除时级联删除
COMMENT ON COLUMN roadmap_notes.author_id IS '笔记作者用户 ID，用户删除时级联删除';
-- 笔记标题
COMMENT ON COLUMN roadmap_notes.title IS '笔记标题';
-- 笔记 Markdown 正文，默认空串
COMMENT ON COLUMN roadmap_notes.content_md IS '笔记 Markdown 正文，默认空串';
-- 笔记标签数组，默认空数组
COMMENT ON COLUMN roadmap_notes.tags IS '笔记标签数组，默认空数组';
-- 笔记可见性：private（仅作者可见）、roadmap（路线图内可见），默认 private
COMMENT ON COLUMN roadmap_notes.visibility IS '笔记可见性：private（仅作者可见）、roadmap（路线图内可见），默认 private';
-- 笔记内容哈希，用于同步变更检测，默认空串
COMMENT ON COLUMN roadmap_notes.content_hash IS '笔记内容哈希，用于同步变更检测，默认空串';
-- 笔记创建时间
COMMENT ON COLUMN roadmap_notes.created_at IS '笔记创建时间';
-- 笔记最后更新时间
COMMENT ON COLUMN roadmap_notes.updated_at IS '笔记最后更新时间';

-- 路线图笔记同步关系表：记录笔记同步至文档库或收件箱的目标映射及自动同步状态
COMMENT ON TABLE roadmap_note_syncs IS '路线图笔记同步关系表：记录笔记同步至文档库或收件箱的目标映射及自动同步状态';
-- 同步映射主键 UUID
COMMENT ON COLUMN roadmap_note_syncs.id IS '同步映射主键 UUID';
-- 源路线图笔记 ID，笔记删除时级联删除映射
COMMENT ON COLUMN roadmap_note_syncs.note_id IS '源路线图笔记 ID，笔记删除时级联删除映射';
-- 同步目标类型：document（文档）或 inbox（收件箱条目），默认 document
COMMENT ON COLUMN roadmap_note_syncs.target_kind IS '同步目标类型：document（文档）或 inbox（收件箱条目），默认 document';
-- 目标文档 ID（target_kind=document 时必填），文档删除时级联删除映射
COMMENT ON COLUMN roadmap_note_syncs.document_id IS '目标文档 ID（target_kind=document 时必填），文档删除时级联删除映射';
-- 目标收件箱条目 ID（target_kind=inbox 时必填），条目删除时级联删除映射
COMMENT ON COLUMN roadmap_note_syncs.inbox_item_id IS '目标收件箱条目 ID（target_kind=inbox 时必填），条目删除时级联删除映射';
-- 同步目标所属空间 ID，空间删除时级联删除映射
COMMENT ON COLUMN roadmap_note_syncs.target_space_id IS '同步目标所属空间 ID，空间删除时级联删除映射';
-- 同步为文档时的文档类型：rfc、tech_doc、faq、blog，可为空
COMMENT ON COLUMN roadmap_note_syncs.target_doc_type IS '同步为文档时的文档类型：rfc、tech_doc、faq、blog，可为空';
-- 同步为文档时的父级目录/文档 ID，父节点删除时置空
COMMENT ON COLUMN roadmap_note_syncs.target_parent_id IS '同步为文档时的父级目录/文档 ID，父节点删除时置空';
-- 是否开启变更自动同步，默认 false
COMMENT ON COLUMN roadmap_note_syncs.auto_sync IS '是否开启变更自动同步，默认 false';
-- 最近一次同步完成时的内容哈希，默认空串
COMMENT ON COLUMN roadmap_note_syncs.last_synced_hash IS '最近一次同步完成时的内容哈希，默认空串';
-- 最近一次同步时间
COMMENT ON COLUMN roadmap_note_syncs.last_synced_at IS '最近一次同步时间';
-- 同步映射创建时间
COMMENT ON COLUMN roadmap_note_syncs.created_at IS '同步映射创建时间';

-- 统一「个人 -> 团队空间」同步映射表
COMMENT ON TABLE team_sync_links IS '个人到团队空间同步映射表：记录个人侧资源同步到团队空间的目标映射及自动同步状态';
-- 同步映射主键 UUID
COMMENT ON COLUMN team_sync_links.id IS '同步映射主键 UUID';
-- 源资源类型，覆盖个人侧各类可同步实体
COMMENT ON COLUMN team_sync_links.source_kind IS '源资源类型：document、roadmap、checkin、quiz、inbox、snippet、template、qa_conversation、qa_message';
-- 源资源记录 ID
COMMENT ON COLUMN team_sync_links.source_id IS '源资源记录 ID';
-- 源资源归属用户 ID，用户删除时级联删除映射
COMMENT ON COLUMN team_sync_links.owner_id IS '源资源归属用户 ID，用户删除时级联删除映射';
-- 目标团队空间内的资源类型：document、roadmap、snippet、template
COMMENT ON COLUMN team_sync_links.target_kind IS '目标团队空间内的资源类型：document、roadmap、snippet、template';
-- 目标资源记录 ID
COMMENT ON COLUMN team_sync_links.target_id IS '目标资源记录 ID';
-- 目标团队空间 ID，空间删除时级联删除映射
COMMENT ON COLUMN team_sync_links.target_space_id IS '目标团队空间 ID，空间删除时级联删除映射';
-- 是否开启源变更自动同步至团队空间，默认 false
COMMENT ON COLUMN team_sync_links.auto_sync IS '是否开启源变更自动同步至团队空间，默认 false';
-- 最近一次同步时的源内容哈希，默认空串
COMMENT ON COLUMN team_sync_links.last_synced_hash IS '最近一次同步时的源内容哈希，默认空串';
-- 最近一次同步完成时间
COMMENT ON COLUMN team_sync_links.last_synced_at IS '最近一次同步完成时间';
-- 映射记录创建时间
COMMENT ON COLUMN team_sync_links.created_at IS '映射记录创建时间';

-- 跨空间同步附件去重映射，避免重复同步生成冗余磁盘文件并防止跨空间 404 裂图
COMMENT ON TABLE team_sync_assets IS '跨空间同步附件去重映射表：记录源附件同步到目标团队空间后的附件对应关系';
-- 源空间附件 ID，源附件删除时级联删除映射
COMMENT ON COLUMN team_sync_assets.source_asset_id IS '源空间附件 ID，源附件删除时级联删除映射';
-- 目标团队空间 ID，目标空间删除时级联删除映射
COMMENT ON COLUMN team_sync_assets.target_space_id IS '目标团队空间 ID，目标空间删除时级联删除映射';
-- 同步到目标空间后的附件 ID，目标附件删除时级联删除映射
COMMENT ON COLUMN team_sync_assets.target_asset_id IS '同步到目标空间后的附件 ID，目标附件删除时级联删除映射';
-- 附件映射记录创建时间
COMMENT ON COLUMN team_sync_assets.created_at IS '附件映射记录创建时间';

-- RAG 评测用例表：保存问题、期望命中文档/关键词、拒答预期及最近一次运行结果
COMMENT ON TABLE rag_eval_cases IS 'RAG 评测用例表：保存问题、期望命中文档/关键词、拒答预期及最近一次运行结果';
-- 评测用例主键 UUID
COMMENT ON COLUMN rag_eval_cases.id IS '评测用例主键 UUID';
-- 关联空间 ID；为空表示全局评测集，空间删除时级联删除
COMMENT ON COLUMN rag_eval_cases.space_id IS '关联空间 ID；为空表示全局评测集，空间删除时级联删除';
-- 评测问题文本
COMMENT ON COLUMN rag_eval_cases.question IS '评测问题文本';
-- 预期应召回的文档 ID 列表，默认空数组
COMMENT ON COLUMN rag_eval_cases.expected_doc_ids IS '预期应召回的文档 ID 列表，默认空数组';
-- 预期回答应包含的关键词列表，默认空数组
COMMENT ON COLUMN rag_eval_cases.expected_keywords IS '预期回答应包含的关键词列表，默认空数组';
-- 是否预期系统应给出无答案/拒答，默认 false
COMMENT ON COLUMN rag_eval_cases.expect_no_answer IS '是否预期系统应给出无答案/拒答，默认 false';
-- 最近一次执行评测的时间，可为空
COMMENT ON COLUMN rag_eval_cases.last_run_at IS '最近一次执行评测的时间，可为空';
-- 最近一次执行评测的结果详情 JSONB，可为空
COMMENT ON COLUMN rag_eval_cases.last_result IS '最近一次执行评测的结果详情 JSONB，可为空';
-- 创建者用户 ID；用户删除时置空以保留用例
COMMENT ON COLUMN rag_eval_cases.created_by IS '创建者用户 ID；用户删除时置空以保留用例';
-- 评测用例创建时间
COMMENT ON COLUMN rag_eval_cases.created_at IS '评测用例创建时间';
-- 评测用例最后更新时间
COMMENT ON COLUMN rag_eval_cases.updated_at IS '评测用例最后更新时间';

-- RSS/Atom 订阅源配置表：定义抓取地址、落库目标、轮询周期及运行状态
COMMENT ON TABLE rss_subscriptions IS 'RSS/Atom 订阅源配置表：定义抓取地址、落库目标、轮询周期及运行状态';
-- 订阅源主键 UUID
COMMENT ON COLUMN rss_subscriptions.id IS '订阅源主键 UUID';
-- 所属空间 ID，空间删除时级联删除订阅
COMMENT ON COLUMN rss_subscriptions.space_id IS '所属空间 ID，空间删除时级联删除订阅';
-- 订阅源显示名称
COMMENT ON COLUMN rss_subscriptions.name IS '订阅源显示名称';
-- RSS 或 Atom Feed 地址 URL
COMMENT ON COLUMN rss_subscriptions.feed_url IS 'RSS 或 Atom Feed 地址 URL';
-- 抓取内容落库目标类型：doc_draft（文档草稿）或 inbox（收件箱），默认 doc_draft
COMMENT ON COLUMN rss_subscriptions.target_kind IS '抓取内容落库目标类型：doc_draft（文档草稿）或 inbox（收件箱），默认 doc_draft';
-- 自动轮询间隔分钟数，默认 180 分钟
COMMENT ON COLUMN rss_subscriptions.poll_interval_minutes IS '自动轮询间隔分钟数，默认 180 分钟，且不得小于 15 分钟';
-- 是否启用该订阅源，默认 true
COMMENT ON COLUMN rss_subscriptions.enabled IS '是否启用该订阅源，默认 true';
-- 最近一次轮询时间，可为空
COMMENT ON COLUMN rss_subscriptions.last_polled_at IS '最近一次轮询时间，可为空';
-- 最近一次轮询错误信息，正常时为空
COMMENT ON COLUMN rss_subscriptions.last_error IS '最近一次轮询错误信息，正常时为空';
-- 订阅创建者用户 ID，用户删除时级联删除
COMMENT ON COLUMN rss_subscriptions.created_by IS '订阅创建者用户 ID，用户删除时级联删除';
-- 订阅创建时间
COMMENT ON COLUMN rss_subscriptions.created_at IS '订阅创建时间';
-- 订阅最后更新时间
COMMENT ON COLUMN rss_subscriptions.updated_at IS '订阅最后更新时间';

-- RSS 已抓取条目去重表：记录每个订阅源已入库条目的哈希，避免重复导入
COMMENT ON TABLE rss_ingested_items IS 'RSS 已抓取条目去重表：记录每个订阅源已入库条目的哈希，避免重复导入';
-- 所属订阅源 ID，订阅源删除时级联清理去重记录
COMMENT ON COLUMN rss_ingested_items.subscription_id IS '所属订阅源 ID，订阅源删除时级联清理去重记录';
-- 条目唯一哈希标识，用于去重比对
COMMENT ON COLUMN rss_ingested_items.item_hash IS '条目唯一哈希标识，用于去重比对';
-- 条目标题快照，默认空串
COMMENT ON COLUMN rss_ingested_items.title IS '条目标题快照，默认空串';
-- 条目原文链接快照，默认空串
COMMENT ON COLUMN rss_ingested_items.link IS '条目原文链接快照，默认空串';
-- 条目入库时间
COMMENT ON COLUMN rss_ingested_items.ingested_at IS '条目入库时间';

-- 自定义模型路由表（按任务场景与可选空间配置主/备降级模型）
COMMENT ON TABLE model_routes IS '自定义模型路由表：按任务场景与可选空间配置主选模型与备用降级模型';
-- 模型路由规则主键 UUID
COMMENT ON COLUMN model_routes.id IS '模型路由规则主键 UUID';
-- 任务场景类型：chat、deep_synthesis、assist、ocr、embedding、rerank
COMMENT ON COLUMN model_routes.task_type IS '任务场景类型：chat、deep_synthesis、assist、ocr、embedding、rerank';
-- 生效空间 ID；为空表示全局默认路由，空间删除时级联删除路由
COMMENT ON COLUMN model_routes.space_id IS '生效空间 ID；为空表示全局默认路由，空间删除时级联删除路由';
-- 主选 AI 模型 ID，模型删除时级联删除该路由
COMMENT ON COLUMN model_routes.primary_model_id IS '主选 AI 模型 ID，模型删除时级联删除该路由';
-- 备用降级 AI 模型 ID，可为空；模型删除时置空
COMMENT ON COLUMN model_routes.fallback_model_id IS '备用降级 AI 模型 ID，可为空；模型删除时置空';
-- 路由规则创建时间
COMMENT ON COLUMN model_routes.created_at IS '路由规则创建时间';
-- 路由规则最后更新时间
COMMENT ON COLUMN model_routes.updated_at IS '路由规则最后更新时间';

-- +goose Down
-- 回滚：清除本迁移写入的全部业务表及列备注
-- +goose StatementBegin
DO $$
DECLARE
    rec RECORD;
BEGIN
    -- 清除业务表备注
    FOR rec IN
        SELECT c.relname AS table_name
        FROM pg_class c
        JOIN pg_namespace n ON n.oid = c.relnamespace
        WHERE n.nspname = 'public'
          AND c.relkind = 'r'
          AND c.relname IN (
              'users', 'spaces', 'space_members', 'share_links', 'api_tokens', 'documents',
              'backup_records', 'ai_models', 'document_chunks', 'qa_conversations', 'qa_messages',
              'roadmaps', 'roadmap_stages', 'roadmap_nodes', 'user_node_progress', 'learning_checkins',
              'user_invites', 'attachments', 'document_revisions', 'document_links', 'document_comments',
              'document_templates', 'inbox_items', 'code_snippets', 'media_assets', 'git_sync_repos',
              'doc_requests', 'system_settings', 'roadmap_node_quizzes', 'audit_logs', 'roadmap_notes',
              'roadmap_note_syncs', 'team_sync_links', 'team_sync_assets', 'rag_eval_cases',
              'rss_subscriptions', 'rss_ingested_items', 'model_routes'
          )
    LOOP
        EXECUTE format('COMMENT ON TABLE %I IS NULL', rec.table_name);
    END LOOP;

    -- 清除业务列备注
    FOR rec IN
        SELECT c.relname AS table_name, a.attname AS column_name
        FROM pg_class c
        JOIN pg_namespace n ON n.oid = c.relnamespace
        JOIN pg_attribute a ON a.attrelid = c.oid
        WHERE n.nspname = 'public'
          AND c.relkind = 'r'
          AND c.relname IN (
              'users', 'spaces', 'space_members', 'share_links', 'api_tokens', 'documents',
              'backup_records', 'ai_models', 'document_chunks', 'qa_conversations', 'qa_messages',
              'roadmaps', 'roadmap_stages', 'roadmap_nodes', 'user_node_progress', 'learning_checkins',
              'user_invites', 'attachments', 'document_revisions', 'document_links', 'document_comments',
              'document_templates', 'inbox_items', 'code_snippets', 'media_assets', 'git_sync_repos',
              'doc_requests', 'system_settings', 'roadmap_node_quizzes', 'audit_logs', 'roadmap_notes',
              'roadmap_note_syncs', 'team_sync_links', 'team_sync_assets', 'rag_eval_cases',
              'rss_subscriptions', 'rss_ingested_items', 'model_routes'
          )
          AND a.attnum > 0
          AND NOT a.attisdropped
    LOOP
        EXECUTE format('COMMENT ON COLUMN %I.%I IS NULL', rec.table_name, rec.column_name);
    END LOOP;
END $$;
-- +goose StatementEnd
