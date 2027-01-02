-- user_messages.timezone is the sender's IANA time zone, which dates the
-- message for the model.
CREATE TABLE `user_messages_new` (
	`id` text,
	`timestamp` datetime NOT NULL,
	`text` text NOT NULL,
	`timezone` text NOT NULL,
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
INSERT INTO `user_messages_new` (`id`, `timestamp`, `text`, `timezone`, `chat_id`, `user_id`, `turn_id`, `kind`, `model`, `effort`, `wakeup_id`)
	SELECT `id`, `timestamp`, `text`, '', `chat_id`, `user_id`, `turn_id`, `kind`, `model`, `effort`, `wakeup_id` FROM `user_messages`;
DROP TABLE `user_messages`;
ALTER TABLE `user_messages_new` RENAME TO `user_messages`;
CREATE INDEX `idx_user_messages_wakeup_id` ON `user_messages`(`wakeup_id`);
CREATE INDEX `idx_user_messages_turn_id` ON `user_messages`(`turn_id`);
CREATE INDEX `idx_user_messages_chat_ts` ON `user_messages`(`chat_id`,`timestamp`);
