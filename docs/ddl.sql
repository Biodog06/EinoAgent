CREATE TABLE users (
                       id BIGINT AUTO_INCREMENT PRIMARY KEY COMMENT '用户唯一标识',
                       username VARCHAR(255) NOT NULL UNIQUE COMMENT '用户名，唯一',
                       password VARCHAR(255) NOT NULL COMMENT '加密后的密码',
                       role ENUM('USER', 'ADMIN') NOT NULL DEFAULT 'USER' COMMENT '用户角色',
                       org_tags VARCHAR(255) DEFAULT NULL COMMENT '用户所属组织标签，多个用逗号分隔',
                       primary_org VARCHAR(50) CHARACTER SET utf8mb4 COLLATE utf8mb4_bin DEFAULT NULL COMMENT '用户主组织标签',
                       created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP COMMENT '创建时间',
                       updated_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP COMMENT '更新时间',
                       INDEX idx_username (username) COMMENT '用户名索引'
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='用户表';


CREATE TABLE organization_tags (
                                   tag_id VARCHAR(255) CHARACTER SET utf8mb4 COLLATE utf8mb4_bin PRIMARY KEY COMMENT '标签唯一标识',
                                   name VARCHAR(100) NOT NULL COMMENT '标签名称',
                                   description TEXT COMMENT '描述',
                                   parent_tag VARCHAR(255) CHARACTER SET utf8mb4 COLLATE utf8mb4_bin DEFAULT NULL COMMENT '父标签ID',
                                   created_by BIGINT NOT NULL COMMENT '创建者ID',
                                   created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP COMMENT '创建时间',
                                   updated_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP COMMENT '更新时间',
                                   FOREIGN KEY (parent_tag) REFERENCES organization_tags(tag_id) ON DELETE SET NULL,
                                   FOREIGN KEY (created_by) REFERENCES users(id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='组织标签表';


CREATE TABLE file_upload (
                             id           BIGINT           NOT NULL AUTO_INCREMENT COMMENT '主键',
                             file_md5     VARCHAR(32)      NOT NULL COMMENT '文件 MD5',
                             file_name    VARCHAR(255)     NOT NULL COMMENT '文件名称',
                             total_size   BIGINT           NOT NULL COMMENT '文件大小',
                             status       TINYINT          NOT NULL DEFAULT 0 COMMENT '上传状态',
                             user_id      VARCHAR(64)      NOT NULL COMMENT '用户 ID',
                             org_tag      VARCHAR(50)      DEFAULT NULL COMMENT '组织标签',
                             is_public    TINYINT(1)       NOT NULL DEFAULT 0 COMMENT '是否公开',
                             created_at   TIMESTAMP        NOT NULL DEFAULT CURRENT_TIMESTAMP COMMENT '创建时间',
                             merged_at    TIMESTAMP        NULL DEFAULT NULL ON UPDATE CURRENT_TIMESTAMP COMMENT '合并时间',
                             PRIMARY KEY (id),
                             UNIQUE KEY uk_md5_user (file_md5, user_id),
                             INDEX idx_user (user_id),
                             INDEX idx_org_tag (org_tag)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='文件上传记录';


CREATE TABLE chunk_info (
                            id BIGINT AUTO_INCREMENT PRIMARY KEY COMMENT '分块记录唯一标识',
                            file_md5 VARCHAR(32) NOT NULL COMMENT '关联的文件MD5值',
                            chunk_index INT NOT NULL COMMENT '分块序号',
                            chunk_md5 VARCHAR(32) NOT NULL COMMENT '分块的MD5值',
                            storage_path VARCHAR(255) NOT NULL COMMENT '分块在存储系统中的路径'
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='文件分块信息表';


CREATE TABLE document_vectors (
                                  vector_id BIGINT AUTO_INCREMENT PRIMARY KEY COMMENT '向量记录唯一标识',
                                  file_md5 VARCHAR(32) NOT NULL COMMENT '关联的文件MD5值',
                                  chunk_id INT NOT NULL COMMENT '文本分块序号',
                                  text_content TEXT COMMENT '文本内容',
                                  model_version VARCHAR(32) COMMENT '向量模型版本',
                                  user_id VARCHAR(64) NOT NULL COMMENT '上传用户ID',
                                  org_tag VARCHAR(50) COMMENT '文件所属组织标签',
                                  is_public TINYINT(1) NOT NULL DEFAULT 0 COMMENT '文件是否公开'
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='文档向量存储表';


INSERT INTO users (username, password, role) VALUES ('admin', '$2a$10$CuNbcCAjuZPTu/VnBT/kgeU4Pu.bcEo23GJxvugZt/3yTQ8iIF4hC', 'ADMIN');
INSERT INTO users (username, password, role) VALUES ('testuser', '$2a$10$zUiAOXogIuHnNyR7vf8Q3usknDJcvmbc.36Kl2iC0gdAWyrecoGZa', 'USER');

-- 初始化用户对应的私人组织标签，并绑定到用户
INSERT INTO organization_tags (tag_id, name, description, parent_tag, created_by)
SELECT 'PRIVATE_admin', 'admin的私人空间', '用户的私人组织标签，仅用户本人可访问', NULL, id
FROM users WHERE username = 'admin';

INSERT INTO organization_tags (tag_id, name, description, parent_tag, created_by)
SELECT 'PRIVATE_testuser', 'testuser的私人空间', '用户的私人组织标签，仅用户本人可访问', NULL, id
FROM users WHERE username = 'testuser';

UPDATE users SET org_tags = 'PRIVATE_admin', primary_org = 'PRIVATE_admin' WHERE username = 'admin';
UPDATE users SET org_tags = 'PRIVATE_testuser', primary_org = 'PRIVATE_testuser' WHERE username = 'testuser';


-- ============================
-- 长期记忆相关表
-- ============================

CREATE TABLE conversation_messages (
                                       id          BIGINT AUTO_INCREMENT PRIMARY KEY COMMENT '主键',
                                       user_id     BIGINT NOT NULL COMMENT '用户ID',
                                       role        VARCHAR(16) NOT NULL COMMENT 'user / assistant',
                                       content     MEDIUMTEXT NOT NULL COMMENT '消息内容',
                                       turn_index  INT NOT NULL COMMENT '消息序号，单用户内单调递增',
                                       created_at  TIMESTAMP DEFAULT CURRENT_TIMESTAMP COMMENT '创建时间',
                                       UNIQUE KEY uk_user_turn (user_id, turn_index),
                                       INDEX idx_user_created (user_id, created_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='聊天消息持久化（记忆生成素材）';

CREATE TABLE user_memories (
                               id            BIGINT AUTO_INCREMENT PRIMARY KEY COMMENT '主键',
                               user_id       BIGINT NOT NULL COMMENT '用户ID',
                               category      VARCHAR(32) NOT NULL COMMENT 'profile/preference/fact/feedback',
                               content       TEXT NOT NULL COMMENT '记忆内容',
                               source_range  VARCHAR(64) DEFAULT NULL COMMENT '素材范围，如 turn:120-170',
                               confidence    FLOAT DEFAULT 1.0 COMMENT '小模型自评置信度',
                               audited       TINYINT DEFAULT 0 COMMENT '0未审 1已审通过 2审核改写',
                               version       INT DEFAULT 1 COMMENT '版本号，每次更新+1',
                               created_at    TIMESTAMP DEFAULT CURRENT_TIMESTAMP COMMENT '创建时间',
                               updated_at    TIMESTAMP DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP COMMENT '更新时间',
                               INDEX idx_user_category (user_id, category)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='用户长期记忆主表';

CREATE TABLE user_memory_state (
                                   user_id                BIGINT PRIMARY KEY COMMENT '用户ID',
                                   turn_count             INT DEFAULT 0 COMMENT '自上次记忆生成以来的累计轮数',
                                   last_full_at           TIMESTAMP NULL DEFAULT NULL COMMENT '上次全量生成时间',
                                   last_incr_at           TIMESTAMP NULL DEFAULT NULL COMMENT '上次增量生成时间',
                                   last_active_at         TIMESTAMP NULL DEFAULT NULL COMMENT '最近一次有消息',
                                   full_done              TINYINT DEFAULT 0 COMMENT '是否已完成首次全量',
                                   pending_task_batch_id  VARCHAR(64) DEFAULT NULL COMMENT '当前进行中的任务ID，用作单进程去重锁'
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='用户记忆生成状态';

CREATE TABLE context_blocks (
    id             BIGINT AUTO_INCREMENT PRIMARY KEY COMMENT '主键',
    user_id        BIGINT NOT NULL COMMENT '用户ID',
    block_id       INT NOT NULL COMMENT '用户内单调递增块编号',
    type           VARCHAR(32) NOT NULL COMMENT 'user_message/assistant_message/tool_call/tool_result',
    state          VARCHAR(16) NOT NULL DEFAULT 'active' COMMENT 'active/compressed/deleted',
    token_estimate INT DEFAULT 0 COMMENT '粗估 token 数',
    content_path   VARCHAR(255) COMMENT '磁盘文件路径',
    summary        TEXT COMMENT '压缩摘要',
    tool_name      VARCHAR(64) COMMENT '工具名称（tool_result 时有值）',
    created_at     TIMESTAMP DEFAULT CURRENT_TIMESTAMP COMMENT '创建时间',
    updated_at     TIMESTAMP DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP COMMENT '更新时间',
    UNIQUE KEY uk_user_block (user_id, block_id),
    INDEX idx_user_state (user_id, state)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='上下文块元数据';

