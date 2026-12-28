-- users.email links a Cloudflare Access identity to its user.
CREATE TABLE `users_new` (
	`id` text,
	`name` text NOT NULL,
	`email` text NOT NULL,
	`password_hash` text NOT NULL,
	PRIMARY KEY (`id`),
	CONSTRAINT `chk_users_id` CHECK (id GLOB 'user_?*')
);
INSERT INTO `users_new` (`id`, `name`, `email`, `password_hash`) SELECT `id`, `name`, '', `password_hash` FROM `users`;
DROP TABLE `users`;
ALTER TABLE `users_new` RENAME TO `users`;
CREATE UNIQUE INDEX `idx_users_name` ON `users`(`name`);
CREATE UNIQUE INDEX `idx_users_email` ON `users`(`email`) WHERE email != '';
