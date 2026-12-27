-- The schema as it was when ave started versioning it.

CREATE TABLE `chats` (
	`id` text,
	`user_id` text NOT NULL,
	`created_at` datetime,
	PRIMARY KEY (`id`),
	CONSTRAINT `chk_chats_id` CHECK (id GLOB 'chat_?*')
);
CREATE INDEX `idx_chats_user_id` ON `chats`(`user_id`);

CREATE TABLE `bots` (
	`id` text,
	`name` text NOT NULL,
	PRIMARY KEY (`id`),
	CONSTRAINT `chk_bots_id` CHECK (id GLOB 'bot_?*')
);

CREATE TABLE `users` (
	`id` text,
	`name` text NOT NULL,
	`password_hash` text NOT NULL,
	PRIMARY KEY (`id`),
	CONSTRAINT `chk_users_id` CHECK (id GLOB 'user_?*')
);
CREATE UNIQUE INDEX `idx_users_name` ON `users`(`name`);

CREATE TABLE `sessions` (
	`id` text,
	`user_id` text NOT NULL,
	`created_at` datetime,
	`expires_at` datetime NOT NULL,
	PRIMARY KEY (`id`),
	CONSTRAINT `fk_sessions_user` FOREIGN KEY (`user_id`) REFERENCES `users`(`id`)
);
CREATE INDEX `idx_sessions_expires_at` ON `sessions`(`expires_at`);
CREATE INDEX `idx_sessions_user_id` ON `sessions`(`user_id`);

CREATE TABLE `user_messages` (
	`id` text,
	`timestamp` datetime NOT NULL,
	`text` text NOT NULL,
	`chat_id` text NOT NULL,
	`user_id` text NOT NULL,
	`turn_id` text,
	`kind` text NOT NULL,
	`model` text NOT NULL,
	`effort` text NOT NULL,
	`wakeup_id` text,
	PRIMARY KEY (`id`),
	CONSTRAINT `fk_user_messages_chat` FOREIGN KEY (`chat_id`) REFERENCES `chats`(`id`),
	CONSTRAINT `fk_user_messages_user` FOREIGN KEY (`user_id`) REFERENCES `users`(`id`),
	CONSTRAINT `chk_user_messages_id` CHECK (id GLOB 'usermsg_?*')
);
CREATE INDEX `idx_user_messages_wakeup_id` ON `user_messages`(`wakeup_id`);
CREATE INDEX `idx_user_messages_turn_id` ON `user_messages`(`turn_id`);
CREATE INDEX `idx_user_messages_chat_ts` ON `user_messages`(`chat_id`,`timestamp`);

CREATE TABLE `bot_messages` (
	`id` text,
	`timestamp` datetime NOT NULL,
	`text` text NOT NULL,
	`chat_id` text NOT NULL,
	`bot_id` text NOT NULL,
	`turn_id` text NOT NULL,
	`citations` text,
	`steps` text,
	`todo` text,
	PRIMARY KEY (`id`),
	CONSTRAINT `fk_bot_messages_bot` FOREIGN KEY (`bot_id`) REFERENCES `bots`(`id`),
	CONSTRAINT `fk_bot_messages_chat` FOREIGN KEY (`chat_id`) REFERENCES `chats`(`id`),
	CONSTRAINT `chk_bot_messages_id` CHECK (id GLOB 'botmsg_?*')
);
CREATE INDEX `idx_bot_messages_turn_id` ON `bot_messages`(`turn_id`);
CREATE INDEX `idx_bot_messages_chat_ts` ON `bot_messages`(`chat_id`,`timestamp`);

CREATE TABLE `turns` (
	`id` text,
	`chat_id` text NOT NULL,
	`status` text NOT NULL,
	`error` text,
	`attempts` integer NOT NULL,
	`agent` text NOT NULL,
	`model` text NOT NULL,
	`created_at` datetime,
	`started_at` datetime,
	`finished_at` datetime,
	`input_tokens` integer,
	`output_tokens` integer,
	`cache_read_tokens` integer,
	`cache_write_tokens` integer,
	`web_searches` integer,
	`messages` text,
	`live_steps` text,
	`todo` text,
	`context_tokens` integer NOT NULL,
	PRIMARY KEY (`id`),
	CONSTRAINT `fk_turns_chat` FOREIGN KEY (`chat_id`) REFERENCES `chats`(`id`),
	CONSTRAINT `chk_turns_id` CHECK (id GLOB 'turn_?*')
);
CREATE INDEX `idx_turns_chat_status` ON `turns`(`chat_id`,`status`);

CREATE TABLE `chat_settings` (
	`chat_id` text,
	`setting_key` text,
	`setting_value` text NOT NULL,
	`updated_at` datetime,
	PRIMARY KEY (`chat_id`,`setting_key`),
	CONSTRAINT `fk_chat_settings_chat` FOREIGN KEY (`chat_id`) REFERENCES `chats`(`id`)
);

CREATE TABLE `tool_approvals` (
	`id` text,
	`chat_id` text NOT NULL,
	`turn_id` text NOT NULL,
	`call_id` text NOT NULL,
	`interrupt_id` text NOT NULL,
	`tool` text NOT NULL,
	`arguments` text NOT NULL,
	`status` text NOT NULL,
	`decided_by` text NOT NULL,
	`reason` text NOT NULL,
	`created_at` datetime,
	`decided_at` datetime,
	PRIMARY KEY (`id`),
	CONSTRAINT `fk_tool_approvals_chat` FOREIGN KEY (`chat_id`) REFERENCES `chats`(`id`),
	CONSTRAINT `chk_tool_approvals_id` CHECK (id GLOB 'approval_?*')
);
CREATE INDEX `idx_tool_approvals_status` ON `tool_approvals`(`status`);
CREATE INDEX `idx_tool_approvals_turn_id` ON `tool_approvals`(`turn_id`);
CREATE INDEX `idx_tool_approvals_chat_id` ON `tool_approvals`(`chat_id`);

CREATE TABLE `tool_rules` (
	`chat_id` text,
	`tool` text,
	`arguments` text,
	`created_at` datetime,
	PRIMARY KEY (`chat_id`,`tool`,`arguments`),
	CONSTRAINT `fk_tool_rules_chat` FOREIGN KEY (`chat_id`) REFERENCES `chats`(`id`)
);

CREATE TABLE `turn_checkpoints` (
	`turn_id` text,
	`data` blob NOT NULL,
	`updated_at` datetime,
	PRIMARY KEY (`turn_id`)
);

CREATE TABLE `chat_wakeups` (
	`id` text,
	`chat_id` text NOT NULL,
	`cron` text NOT NULL,
	`timezone` text NOT NULL,
	`mode` text NOT NULL,
	`prompt` text NOT NULL,
	`next_run_at` datetime,
	`last_run_at` datetime,
	`created_at` datetime,
	`updated_at` datetime,
	PRIMARY KEY (`id`),
	CONSTRAINT `fk_chat_wakeups_chat` FOREIGN KEY (`chat_id`) REFERENCES `chats`(`id`),
	CONSTRAINT `chk_chat_wakeups_id` CHECK (id GLOB 'wakeup_?*')
);
CREATE INDEX `idx_chat_wakeups_next_run_at` ON `chat_wakeups`(`next_run_at`);
CREATE INDEX `idx_chat_wakeups_chat_id` ON `chat_wakeups`(`chat_id`);

CREATE TABLE `user_memories` (
	`id` text,
	`user_id` text NOT NULL,
	`kind` text NOT NULL,
	`title` text NOT NULL,
	`content` text NOT NULL,
	`created_at` datetime,
	`updated_at` datetime,
	PRIMARY KEY (`id`),
	CONSTRAINT `fk_user_memories_user` FOREIGN KEY (`user_id`) REFERENCES `users`(`id`),
	CONSTRAINT `chk_user_memories_id` CHECK (id GLOB 'memory_?*')
);
CREATE INDEX `idx_user_memories_user_id` ON `user_memories`(`user_id`);

CREATE TABLE `chat_files` (
	`id` text,
	`chat_id` text NOT NULL,
	`turn_id` text NOT NULL,
	`call_id` text NOT NULL,
	`name` text NOT NULL,
	`mime_type` text NOT NULL,
	`size` integer NOT NULL,
	`data` blob NOT NULL,
	`created_at` datetime,
	PRIMARY KEY (`id`),
	CONSTRAINT `fk_chat_files_chat` FOREIGN KEY (`chat_id`) REFERENCES `chats`(`id`),
	CONSTRAINT `chk_chat_files_id` CHECK (id GLOB 'file_?*')
);
CREATE INDEX `idx_chat_files_call` ON `chat_files`(`turn_id`,`call_id`);
CREATE INDEX `idx_chat_files_chat_id` ON `chat_files`(`chat_id`);

CREATE TABLE `chat_summaries` (
	`id` text,
	`chat_id` text NOT NULL,
	`text` text NOT NULL,
	`through_turn_id` text NOT NULL,
	`through_at` datetime NOT NULL,
	`tokens_before` integer NOT NULL,
	`created_at` datetime,
	PRIMARY KEY (`id`),
	CONSTRAINT `fk_chat_summaries_chat` FOREIGN KEY (`chat_id`) REFERENCES `chats`(`id`),
	CONSTRAINT `chk_chat_summaries_id` CHECK (id GLOB 'summary_?*')
);
CREATE INDEX `idx_chat_summaries_chat_id` ON `chat_summaries`(`chat_id`);

CREATE TABLE `chat_secrets` (
	`id` text,
	`chat_id` text NOT NULL,
	`name` text NOT NULL,
	`value` text NOT NULL,
	`created_at` datetime,
	PRIMARY KEY (`id`),
	CONSTRAINT `fk_chat_secrets_chat` FOREIGN KEY (`chat_id`) REFERENCES `chats`(`id`),
	CONSTRAINT `chk_chat_secrets_id` CHECK (id GLOB 'secret_?*')
);
CREATE UNIQUE INDEX `idx_chat_secrets_name` ON `chat_secrets`(`chat_id`,`name`);

CREATE TABLE `chat_mcp_servers` (
	`id` text,
	`chat_id` text NOT NULL,
	`name` text NOT NULL,
	`url` text NOT NULL,
	`transport` text NOT NULL,
	`headers` text,
	`auth_header` text NOT NULL,
	`auth_prefix` text NOT NULL,
	`secret_id` text,
	`oauth` numeric NOT NULL,
	`oauth_client_id` text NOT NULL,
	`oauth_scopes` text NOT NULL,
	`oauth_metadata_url` text NOT NULL,
	`oauth_auth_params` text NOT NULL,
	`disabled` numeric NOT NULL,
	`allowed_tools` text,
	`created_at` datetime,
	`updated_at` datetime,
	PRIMARY KEY (`id`),
	CONSTRAINT `fk_chat_mcp_servers_chat` FOREIGN KEY (`chat_id`) REFERENCES `chats`(`id`),
	CONSTRAINT `chk_chat_mcp_servers_id` CHECK (id GLOB 'mcp_?*')
);
CREATE INDEX `idx_chat_mcp_servers_secret_id` ON `chat_mcp_servers`(`secret_id`);
CREATE UNIQUE INDEX `idx_chat_mcp_servers_name` ON `chat_mcp_servers`(`chat_id`,`name`);

CREATE TABLE `chat_mcp_oauth` (
	`mcp_server_id` text,
	`chat_id` text NOT NULL,
	`client_id` text NOT NULL,
	`client_secret` text NOT NULL,
	`redirect_uri` text NOT NULL,
	`access_token` text NOT NULL,
	`token_type` text NOT NULL,
	`refresh_token` text NOT NULL,
	`scope` text NOT NULL,
	`expires_at` datetime,
	`state` text NOT NULL,
	`code_verifier` text NOT NULL,
	`state_expires_at` datetime,
	`updated_at` datetime,
	PRIMARY KEY (`mcp_server_id`)
);
CREATE INDEX `idx_chat_mcp_oauth_state` ON `chat_mcp_oauth`(`state`);
CREATE INDEX `idx_chat_mcp_oauth_chat_id` ON `chat_mcp_oauth`(`chat_id`);

CREATE VIRTUAL TABLE chat_search_index USING fts5(
	chat_id UNINDEXED, source_id UNINDEXED, kind UNINDEXED, at UNINDEXED, text, tokenize = 'porter unicode61');
