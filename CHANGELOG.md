# Changelog

# 0.12.0 (2026-12-29)

## ⚠ BREAKING CHANGES

- **provider:** extend Discord API v10 coverage (#103, [7555189](https://github.com/kirchdev/terraform-provider-discord/commit/7555189b4d3375c9c5aaa7296c4601cefc4ab587)) [#123](https://github.com/kirchdev/terraform-provider-discord/issues/123)
- **provider:** keep updates within the reviewed plan (#104, [911adb0](https://github.com/kirchdev/terraform-provider-discord/commit/911adb0b11cc36fb499cc24df1c801e0a6d6ca3a))

## Bug Fixes

- merge dev into main (#93, [2a570e7](https://github.com/kirchdev/terraform-provider-discord/commit/2a570e7712aaec27bbf397ac93c54282130f1b84))
- **deps:** refresh provider build dependencies and CI (#101, [bd542fe](https://github.com/kirchdev/terraform-provider-discord/commit/bd542fe1b5775bd097f57f4a747567250c9a30cf)) [#123](https://github.com/kirchdev/terraform-provider-discord/issues/123)

## [0.11.0](https://github.com/kirchDev/terraform-provider-discord/compare/v0.10.3...v0.11.0) (2026-11-02)


### Features

* **channel-perms:** manage a channel's permission overwrites exhaustively ([c88ab67](https://github.com/kirchDev/terraform-provider-discord/commit/c88ab67e4bb1f0fb0091dd6e7ed3e51b3bc0b454))


### Bug Fixes

* **deps:** move to go 1.27.3 to close GO-2026-6809 ([e66b2cc](https://github.com/kirchDev/terraform-provider-discord/commit/e66b2cc2966e322c6d6b62b03cff72dc887b9e69))
* **deps:** update the go modules within their minor ([33e0745](https://github.com/kirchDev/terraform-provider-discord/commit/33e0745a9ff4dc0dd59e494d5226bd3ffe22b147))

## [0.10.3](https://github.com/kirchDev/terraform-provider-discord/compare/v0.10.2...v0.10.3) (2026-10-12)


### Bug Fixes

* **deps:** move to go 1.27 ([1d6e069](https://github.com/kirchDev/terraform-provider-discord/commit/1d6e0691ca1a80c5ea3c8876e5f28a8043a946eb))

## [0.10.2](https://github.com/kirchDev/terraform-provider-discord/compare/v0.10.1...v0.10.2) (2026-10-12)


### Bug Fixes

* **deps:** move to go 1.26 and close 22 reachable vulnerabilities ([64f16b6](https://github.com/kirchDev/terraform-provider-discord/commit/64f16b65115ec59c62037ae6f7bc0fbe13281ce8))

## [0.10.1](https://github.com/kirchDev/terraform-provider-discord/compare/v0.10.0...v0.10.1) (2026-09-15)


### Bug Fixes

* **forum:** write REQUIRE_TAG as 1 &lt;&lt; 4, not 1 &lt;&lt; 15 ([f3e0f44](https://github.com/kirchDev/terraform-provider-discord/commit/f3e0f44582c5b659449a8e679165239e82e07aac)), closes [#65](https://github.com/kirchDev/terraform-provider-discord/issues/65)

## [0.10.0](https://github.com/kirchDev/terraform-provider-discord/compare/v0.9.0...v0.10.0) (2026-09-15)


### Features

* **forum:** manage the REQUIRE_TAG flag with require_tag ([c577ee8](https://github.com/kirchDev/terraform-provider-discord/commit/c577ee8224485a09fa8bc6a08e04500e4a684978)), closes [#59](https://github.com/kirchDev/terraform-provider-discord/issues/59)

## [0.9.0](https://github.com/kirchDev/terraform-provider-discord/compare/v0.8.1...v0.9.0) (2026-09-15)


### ⚠ BREAKING CHANGES

* **forum:** discord_forum_channel.available_tags entries require a unique `key`. Add the keys on their own first, leaving every tag where and as it is, then apply.

### Features

* **invite:** grant roles on join with role_ids ([a1dd7af](https://github.com/kirchDev/terraform-provider-discord/commit/a1dd7afcd388b3fccc8f02dee4abfc1422620c0d)), closes [#58](https://github.com/kirchDev/terraform-provider-discord/issues/58)


### Bug Fixes

* **config:** correct the codex policy match examples ([535e304](https://github.com/kirchDev/terraform-provider-discord/commit/535e30495fa3a8bb177e87f7d9d3ba422439c391))
* **forum:** keep tag ids when the forum changes ([bde0717](https://github.com/kirchDev/terraform-provider-discord/commit/bde0717e47b7c8d5d5a17325c8ecb79ee59a9f5c)), closes [#60](https://github.com/kirchDev/terraform-provider-discord/issues/60)
* **forum:** key forum tags on a caller-supplied key ([1a434ff](https://github.com/kirchDev/terraform-provider-discord/commit/1a434ff1c600d86eef904b2aee05cc802825784a)), closes [#60](https://github.com/kirchDev/terraform-provider-discord/issues/60)
* **invite:** keep the best-effort role lookup out of the error path ([1875dc5](https://github.com/kirchDev/terraform-provider-discord/commit/1875dc5005557a3843e290f3ed240702c12f917c)), closes [#58](https://github.com/kirchDev/terraform-provider-discord/issues/58)

## [0.8.1](https://github.com/kirchDev/terraform-provider-discord/compare/v0.8.0...v0.8.1) (2026-09-09)


### Bug Fixes

* **order:** keep discord_role_order below the app's own role ([f80bf75](https://github.com/kirchDev/terraform-provider-discord/commit/f80bf75caf5ac223681b9e09b9cbccd35c763452)), closes [#55](https://github.com/kirchDev/terraform-provider-discord/issues/55)

## [0.8.0](https://github.com/kirchDev/terraform-provider-discord/compare/v0.7.0...v0.8.0) (2026-09-06)


### ⚠ BREAKING CHANGES

* move to pnpm 12
* this repository now requires pnpm 12.

### Features

* **ci:** call the central workflow bodies instead of copying them ([fe9724a](https://github.com/kirchDev/terraform-provider-discord/commit/fe9724a33be6f2b7f987e1cae74e6a2934aba679))


### Bug Fixes

* **ci:** pin the workflow bodies to v0.2.0 and drop paths-ignore ([8641e03](https://github.com/kirchDev/terraform-provider-discord/commit/8641e03bb58a1e7c28b41a4bdc328390538ab581))
* **ci:** pin the workflow bodies to v0.5.0 ([fdedb12](https://github.com/kirchDev/terraform-provider-discord/commit/fdedb12b2f8950677691d98a0807bfbd635f4b07))
* **ci:** pin the workflow bodies to v0.7.0 ([5878f62](https://github.com/kirchDev/terraform-provider-discord/commit/5878f6239df27c6bed709f835b12813ffb9ae714))
* **order:** renumber a dense hierarchy so a fresh role can be placed ([df9ce01](https://github.com/kirchDev/terraform-provider-discord/commit/df9ce018966e1ed9b0bcd3d3dc33d9f2555ca2e4)), closes [#52](https://github.com/kirchDev/terraform-provider-discord/issues/52)


### Reverts

* go back to pnpm 11.25.0 ([a4909d1](https://github.com/kirchDev/terraform-provider-discord/commit/a4909d16f0b5ca4fd579c7c5de99048c90bbfd46))


### Miscellaneous Chores

* move to pnpm 12 ([e857ec8](https://github.com/kirchDev/terraform-provider-discord/commit/e857ec8c9a813c05a9ff4f27d851429dd8c6c269))
* move to pnpm 12 ([cd5e1a7](https://github.com/kirchDev/terraform-provider-discord/commit/cd5e1a7b009fcd3ddff567bebfabf2551bc6c33a))

## [0.7.0](https://github.com/kirchDev/terraform-provider-discord/compare/v0.6.0...v0.7.0) (2026-08-31)


### ⚠ BREAKING CHANGES

* **onboarding:** key prompts and options on a caller-supplied key ([#37](https://github.com/kirchDev/terraform-provider-discord/issues/37))

### Features

* **queue:** cut the queue branch on the first worker PR ([#33](https://github.com/kirchDev/terraform-provider-discord/issues/33)) ([b88e630](https://github.com/kirchDev/terraform-provider-discord/commit/b88e630a41f46793d3be81e9279e4152ca79f74a))


### Bug Fixes

* **ci:** let the queue PR body wrap itself ([374708b](https://github.com/kirchDev/terraform-provider-discord/commit/374708b2ff0d5e5aded114a1ea31c4176188321d))
* **ci:** read the Queue App PEM from this owner's own -ci mirror ([127776e](https://github.com/kirchDev/terraform-provider-discord/commit/127776e5cd0b83962db064b916f4a086f4b67dc6))
* **deps:** update the dependencies across Go, npm and Actions ([#40](https://github.com/kirchDev/terraform-provider-discord/issues/40)) ([7919ef1](https://github.com/kirchDev/terraform-provider-discord/commit/7919ef1dd9e735b75c169e42d8a3a00b1dd9b88d))
* **onboarding:** key prompts and options on a caller-supplied key ([#37](https://github.com/kirchDev/terraform-provider-discord/issues/37)) ([40d5ff1](https://github.com/kirchDev/terraform-provider-discord/commit/40d5ff10b9c9e2ee11a7463df979816d19f115db))
* **order:** order listed roles and channels without displacing their siblings ([#38](https://github.com/kirchDev/terraform-provider-discord/issues/38)) ([5f541fb](https://github.com/kirchDev/terraform-provider-discord/commit/5f541fbadd500944e05d6ae1727542acae375f59))

## [0.6.0](https://github.com/kirchDev/terraform-provider-discord/compare/v0.5.0...v0.6.0) (2026-07-26)


### Features

* route questions, ideas and possible bugs to the Discord forum ([6c2a2cc](https://github.com/kirchDev/terraform-provider-discord/commit/6c2a2cc7311dfd5f90ebd8115d12ad5b9e7e9fec))


### Bug Fixes

* align issue-template labels with the label catalog ([9125b0d](https://github.com/kirchDev/terraform-provider-discord/commit/9125b0d08b7e10cc959a083fd5f9471086245405))

## [0.5.0](https://github.com/kirchDev/terraform-provider-discord/compare/v0.4.0...v0.5.0) (2026-06-26)


### Features

* add discord_message resource ([de68540](https://github.com/kirchDev/terraform-provider-discord/commit/de68540be4245acf8cc73f4c6443ac2ce2623719))

## [0.4.0](https://github.com/kirchDev/terraform-provider-discord/compare/v0.3.2...v0.4.0) (2026-06-26)


### Features

* add discord_member_verification resource ([5accd40](https://github.com/kirchDev/terraform-provider-discord/commit/5accd403c926665863e0868557c91636abad30b3))

## [0.3.2](https://github.com/kirchDev/terraform-provider-discord/compare/v0.3.1...v0.3.2) (2026-06-25)


### Bug Fixes

* **onboarding:** stop inconsistent result on nested ids and descriptions ([8302ed2](https://github.com/kirchDev/terraform-provider-discord/commit/8302ed2d0018714a58e47f992485834c8d233f37))

## [0.3.1](https://github.com/kirchDev/terraform-provider-discord/compare/v0.3.0...v0.3.1) (2026-06-25)


### Bug Fixes

* align dependabot labels to the stack: convention ([540c269](https://github.com/kirchDev/terraform-provider-discord/commit/540c269c3ea873a6ef7887ecb5134fed90512e4c))
* **channels:** never send invalid enum 0 on update ([40bdada](https://github.com/kirchDev/terraform-provider-discord/commit/40bdada4daed4f643fe063a5b04cf58d8de9144b))

## [0.3.0](https://github.com/kirchDev/terraform-provider-discord/compare/v0.2.0...v0.3.0) (2026-06-25)


### ⚠ BREAKING CHANGES

* **onboarding:** the prompts_json attribute is removed; model onboarding prompts with the structured prompts block instead.

### Features

* **onboarding:** model prompts as structured attributes ([8a28067](https://github.com/kirchDev/terraform-provider-discord/commit/8a280679cfce02006ea59a8499b5645db9f10843))

## [0.2.0](https://github.com/kirchDev/terraform-provider-discord/compare/v0.1.0...v0.2.0) (2026-06-25)


### Features

* **automod:** support mention_raid_protection_enabled ([c218d84](https://github.com/kirchDev/terraform-provider-discord/commit/c218d84de4fce3cf468c75d8f0237fb895e29af2))

## 0.1.0 (2026-06-24)


### Features

* add discord_channel_order and surface guild features ([84c2ab6](https://github.com/kirchDev/terraform-provider-discord/commit/84c2ab60af2e74a82f452e891266650f1ef0937f))
* add discord_member_role, discord_forum_post and discord_application ([27f7144](https://github.com/kirchDev/terraform-provider-discord/commit/27f71447c72f64323a065cd66d69be4c083297ed))
* add discord_role_order and surface the guild vanity url code ([6578f92](https://github.com/kirchDev/terraform-provider-discord/commit/6578f92d4e6f0e8d60016b095065f2d4409bcf99))
* add stage instance, guild template, read data sources and settable attributes ([d0c94c0](https://github.com/kirchDev/terraform-provider-discord/commit/d0c94c0edef4675eb59edc21d70f81592ef37e13))
* add stickers, soundboard sounds, application emojis and image attributes ([d84cf1d](https://github.com/kirchDev/terraform-provider-discord/commit/d84cf1d5d626f85de605143ff4656e6e9f1096d7))
* discord provider with rest client, resources and data sources ([f486a42](https://github.com/kirchDev/terraform-provider-discord/commit/f486a42faf5f3f9b3434bc09075a23869a8fe610))


### Bug Fixes

* **invite:** keep max_age and max_uses from the create response ([12aec50](https://github.com/kirchDev/terraform-provider-discord/commit/12aec5033f446ed48a819c7ed252b0f109f723cb))
* mark API-defaulted attributes as computed ([0f09674](https://github.com/kirchDev/terraform-provider-discord/commit/0f09674b35ed1933d86e4980ffc565e7741e673b))
* **member_nickname:** set the bot's own nickname via /members/[@me](https://github.com/me) ([998597c](https://github.com/kirchDev/terraform-provider-discord/commit/998597cd1b0d7b67d53c6d12f8b6485f5f3609e1))
* **scheduled_event:** treat equivalent RFC3339 timestamps as unchanged ([342aef2](https://github.com/kirchDev/terraform-provider-discord/commit/342aef261864c8cd168f034cd2322c96d17316cd))

## Changelog

<!-- release-please populates this file from Conventional Commits on the first release. -->
