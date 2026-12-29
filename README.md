<div align="center">

# 💬 terraform-provider-discord

**Manage your Discord guild infrastructure as code — roles, channels, permissions, members, webhooks, events and moderation, reconciled by OpenTofu**

[![Release](https://img.shields.io/github/v/release/kirchDev/terraform-provider-discord?style=flat-square&label=release&color=5865F2)](https://github.com/kirchDev/terraform-provider-discord/releases/latest)
[![OpenTofu Registry](https://img.shields.io/badge/opentofu-kirchdev%2Fdiscord-FFDA18?style=flat-square&logo=opentofu&logoColor=black)](https://search.opentofu.org/provider/kirchdev/discord/latest)
[![Terraform Registry](https://img.shields.io/badge/terraform-kirchdev%2Fdiscord-7b42bc?style=flat-square&logo=terraform&logoColor=white)](https://registry.terraform.io/providers/kirchDev/discord/latest)
[![Tests](https://img.shields.io/github/actions/workflow/status/kirchDev/terraform-provider-discord/ci.yml?branch=main&style=flat-square&label=tests)](https://github.com/kirchDev/terraform-provider-discord/actions/workflows/ci.yml)
[![License: MIT](https://img.shields.io/github/license/kirchDev/terraform-provider-discord?style=flat-square&color=5865F2)](LICENSE)

</div>

---

```hcl
resource "discord_role" "moderators" {
  server_id   = "123456789012345678"
  name        = "Moderators"
  colors      = { primary_color = data.discord_color.blurple.dec }
  permissions = data.discord_permission.mod.allow_bits
  hoist       = true
}
```

Use one bot token to manage the guilds your bot belongs to and the application it represents. OpenTofu and Terraform reconcile changes through the Discord REST API.

> [!IMPORTANT]
> **Pre-1.0 / beta.** This provider uses the [Discord REST API v10](https://docs.discord.com/developers/reference#api-versioning). Pin a tested release and review the plan before applying an upgrade. The examples on the development branch may need a newer release than the registry currently offers.

## 📦 Install & run

```hcl
terraform {
  required_providers {
    discord = {
      source  = "kirchdev/discord"
      version = "~> 0.1" # Use an exact tested version in production.
    }
  }
}

provider "discord" {} # Reads DISCORD_TOKEN from the environment.

resource "discord_text_channel" "general" {
  server_id = "123456789012345678"
  name      = "general"
  topic     = "Welcome!"
}
```

```bash
# Supply DISCORD_TOKEN through your secret manager first.
tofu init
tofu plan
```

The bot must be a member of every guild you manage, with the permissions for what you change (`Manage Roles`, `Manage Channels`, …).

## ✨ Features

- **💬 Discord as code** — roles, channels, permission overwrites, members, webhooks, invites, events and moderation in HCL.
- **🧩 API coverage** — 51 resources and 86 data sources for guilds, applications and fixed content.
- **🔐 Ergonomic permissions** — the `discord_permission` data source turns named permission keys into the decimal bitfields Discord wants.
- **🔒 Exhaustive channel permissions** — a channel's `permissions` attribute declares every role and member overwrite by permission key and reports out-of-band changes as drift.
- **🚦 Rate-limit aware** — the client honours `retry_after` on `429` responses for every method. Only GET, PUT and DELETE retry server errors. If a POST or PATCH fails, check Discord before retrying.
- **🚀 OpenTofu & Terraform** — published as `kirchdev/discord` on both registries.
- **⚡ Modern stack** — `terraform-plugin-framework` with documentation generated from the schema.

## 🗺️ Coverage

Use the `discord_` prefix for every name below. Each link opens the generated schema and an example. Snowflake IDs and permission bitfields are decimal strings to preserve precision. Other IDs follow their schemas. A poll answer ID is numeric and a lobby membership ID combines two snowflakes.

<details>
<summary>All resources and data sources</summary>

| Area | Resources | Data sources |
| --- | --- | --- |
| Guilds | [`managed_server`](docs/resources/managed_server.md), [`guild_template`](docs/resources/guild_template.md), [`guild_widget`](docs/resources/guild_widget.md), [`welcome_screen`](docs/resources/welcome_screen.md), [`server_onboarding`](docs/resources/server_onboarding.md), [`member_verification`](docs/resources/member_verification.md) | [`server`](docs/data-sources/server.md), [`servers`](docs/data-sources/servers.md), [`guild_preview`](docs/data-sources/guild_preview.md), [`guild_template`](docs/data-sources/guild_template.md), [`guild_templates`](docs/data-sources/guild_templates.md), [`guild_widget`](docs/data-sources/guild_widget.md), [`guild_vanity_url`](docs/data-sources/guild_vanity_url.md), [`welcome_screen`](docs/data-sources/welcome_screen.md), [`server_onboarding`](docs/data-sources/server_onboarding.md), [`guild_home_settings`](docs/data-sources/guild_home_settings.md), [`guild_integrations`](docs/data-sources/guild_integrations.md), [`guild_join_requests`](docs/data-sources/guild_join_requests.md), [`guild_prune_count`](docs/data-sources/guild_prune_count.md), [`guild_audit_log`](docs/data-sources/guild_audit_log.md) |
| Roles and permissions | [`role`](docs/resources/role.md), [`role_everyone`](docs/resources/role_everyone.md), [`role_order`](docs/resources/role_order.md), [`channel_permission`](docs/resources/channel_permission.md) | [`role`](docs/data-sources/role.md), [`roles`](docs/data-sources/roles.md), [`role_member_counts`](docs/data-sources/role_member_counts.md), [`permission`](docs/data-sources/permission.md), [`guild_member_permissions`](docs/data-sources/guild_member_permissions.md), [`guild_role_permissions`](docs/data-sources/guild_role_permissions.md), [`channel_member_permissions`](docs/data-sources/channel_member_permissions.md), [`channel_role_permissions`](docs/data-sources/channel_role_permissions.md) |
| Channels | [`category_channel`](docs/resources/category_channel.md), [`text_channel`](docs/resources/text_channel.md), [`voice_channel`](docs/resources/voice_channel.md), [`news_channel`](docs/resources/news_channel.md), [`stage_channel`](docs/resources/stage_channel.md), [`forum_channel`](docs/resources/forum_channel.md), [`media_channel`](docs/resources/media_channel.md), [`channel_order`](docs/resources/channel_order.md), [`channel_follow`](docs/resources/channel_follow.md) | [`channel`](docs/data-sources/channel.md), [`channels`](docs/data-sources/channels.md), [`voice_regions`](docs/data-sources/voice_regions.md), [`voice_state`](docs/data-sources/voice_state.md) |
| Threads and posts | [`thread`](docs/resources/thread.md), [`thread_member`](docs/resources/thread_member.md), [`forum_post`](docs/resources/forum_post.md) | [`active_threads`](docs/data-sources/active_threads.md), [`archived_threads`](docs/data-sources/archived_threads.md), [`thread_search`](docs/data-sources/thread_search.md), [`thread_member`](docs/data-sources/thread_member.md), [`thread_members`](docs/data-sources/thread_members.md) |
| Members and moderation | [`guild_bot_profile`](docs/resources/guild_bot_profile.md), [`member_nickname`](docs/resources/member_nickname.md), [`member_role`](docs/resources/member_role.md), [`member_roles`](docs/resources/member_roles.md), [`member_flags`](docs/resources/member_flags.md), [`member_timeout`](docs/resources/member_timeout.md), [`guild_ban`](docs/resources/guild_ban.md), [`guild_incident_actions`](docs/resources/guild_incident_actions.md), [`auto_moderation_rule`](docs/resources/auto_moderation_rule.md) | [`user`](docs/data-sources/user.md), [`member`](docs/data-sources/member.md), [`members`](docs/data-sources/members.md), [`guild_ban`](docs/data-sources/guild_ban.md), [`bans`](docs/data-sources/bans.md), [`auto_moderation_rule`](docs/data-sources/auto_moderation_rule.md), [`auto_moderation_rules`](docs/data-sources/auto_moderation_rules.md) |
| Messages | [`message`](docs/resources/message.md), [`message_pin`](docs/resources/message_pin.md), [`message_reaction`](docs/resources/message_reaction.md) | [`message`](docs/data-sources/message.md), [`messages`](docs/data-sources/messages.md), [`channel_pins`](docs/data-sources/channel_pins.md), [`guild_message_search`](docs/data-sources/guild_message_search.md), [`message_reaction_users`](docs/data-sources/message_reaction_users.md), [`poll_answer_voters`](docs/data-sources/poll_answer_voters.md) |
| Invites and webhooks | [`invite`](docs/resources/invite.md), [`invite_target_user`](docs/resources/invite_target_user.md), [`webhook`](docs/resources/webhook.md) | [`invite`](docs/data-sources/invite.md), [`channel_invites`](docs/data-sources/channel_invites.md), [`guild_invites`](docs/data-sources/guild_invites.md), [`invite_target_users`](docs/data-sources/invite_target_users.md), [`webhook`](docs/data-sources/webhook.md), [`channel_webhooks`](docs/data-sources/channel_webhooks.md), [`guild_webhooks`](docs/data-sources/guild_webhooks.md) |
| Events and stages | [`scheduled_event`](docs/resources/scheduled_event.md), [`scheduled_event_exception`](docs/resources/scheduled_event_exception.md), [`stage_instance`](docs/resources/stage_instance.md) | [`scheduled_event`](docs/data-sources/scheduled_event.md), [`scheduled_events`](docs/data-sources/scheduled_events.md), [`scheduled_event_users`](docs/data-sources/scheduled_event_users.md), [`scheduled_event_user_counts`](docs/data-sources/scheduled_event_user_counts.md), [`stage_instance`](docs/data-sources/stage_instance.md) |
| Guild assets | [`emoji`](docs/resources/emoji.md), [`sticker`](docs/resources/sticker.md), [`soundboard_sound`](docs/resources/soundboard_sound.md) | [`emoji`](docs/data-sources/emoji.md), [`emojis`](docs/data-sources/emojis.md), [`sticker`](docs/data-sources/sticker.md), [`stickers`](docs/data-sources/stickers.md), [`sticker_pack`](docs/data-sources/sticker_pack.md), [`sticker_packs`](docs/data-sources/sticker_packs.md), [`soundboard_sound`](docs/data-sources/soundboard_sound.md), [`soundboard_sounds`](docs/data-sources/soundboard_sounds.md) |
| Applications | [`application`](docs/resources/application.md), [`application_bot`](docs/resources/application_bot.md), [`application_command`](docs/resources/application_command.md), [`application_emoji`](docs/resources/application_emoji.md), [`application_role_connection_metadata`](docs/resources/application_role_connection_metadata.md) | [`application`](docs/data-sources/application.md), [`application_bot`](docs/data-sources/application_bot.md), [`application_command`](docs/data-sources/application_command.md), [`application_commands`](docs/data-sources/application_commands.md), [`application_command_permissions`](docs/data-sources/application_command_permissions.md), [`application_emoji`](docs/data-sources/application_emoji.md), [`application_emojis`](docs/data-sources/application_emojis.md), [`application_role_connection_metadata`](docs/data-sources/application_role_connection_metadata.md), [`application_activity_instance`](docs/data-sources/application_activity_instance.md), [`application_identities`](docs/data-sources/application_identities.md), [`application_identities_by_external_id`](docs/data-sources/application_identities_by_external_id.md), [`application_identity_profile`](docs/data-sources/application_identity_profile.md), [`gateway`](docs/data-sources/gateway.md) |
| Subscriptions | [`test_entitlement`](docs/resources/test_entitlement.md) | [`application_skus`](docs/data-sources/application_skus.md), [`application_entitlement`](docs/data-sources/application_entitlement.md), [`application_entitlements`](docs/data-sources/application_entitlements.md), [`sku_subscription`](docs/data-sources/sku_subscription.md), [`sku_subscriptions`](docs/data-sources/sku_subscriptions.md) |
| Server-side lobbies | [`lobby`](docs/resources/lobby.md), [`lobby_member`](docs/resources/lobby_member.md) | [`lobby`](docs/data-sources/lobby.md) |
| Local helpers | — | [`color`](docs/data-sources/color.md), [`local_image`](docs/data-sources/local_image.md), [`local_file`](docs/data-sources/local_file.md) |

</details>

The provider authenticates as a bot. User OAuth flows, live Gateway and voice sessions, interaction responses and bulk moderation actions are outside its scope. The [Discord API specification](https://github.com/discord/discord-api-spec#spec-conventions) is a preview. The [official documentation](https://docs.discord.com/developers/) takes precedence where the two differ.

> [!IMPORTANT]
> Protect your state and saved plans. They can contain webhook URLs, file data, message content, personal identifiers and invite targets. `sensitive` hides values in routine CLI output. It does not remove them from state. Keep the original provider alias when managing resources owned by different bots.

<details>
<summary>Upgrade and ownership notes</summary>

**Coming from v0.11.0?** Follow the [migration guide](MIGRATION.md) before you change the provider version.

- **Roles** — replace `color = n` with `colors = { primary_color = n }`. Use only one form. An unchanged scalar preserves gradients on unrelated edits. Changing the scalar sets a solid color. A configured `colors` object manages all components, so include secondary and tertiary colors you want to keep. Remove `description` from a role because Discord has no matching setting.
- **Guilds** — `discord_managed_server` adopts an existing guild. Discord deprecated guild creation and region selection. This provider never transfers ownership. Onboarding uses PUT and reads back nested prompts and options. Destroying a welcome screen disables it. The legacy `discord_member_verification` endpoint is undocumented. Use a `removed` block with `destroy = false` or carefully remove its state binding to stop managing screening without disabling it.
- **Channels** — the bot needs `VIEW_CHANNEL` for all channels involved in ordering. Pick one owner for overwrites. Use inline `permissions`, separate `discord_channel_permission` resources or category synchronization. Voice status is write-only in the REST API. An explicit empty string clears it.
- **Post tag defaults** — `discord_forum_channel` can set `default_tag_setting` to `match_all` or `match_some` where Discord supports this [v10 OpenAPI field](https://github.com/discord/discord-api-spec#spec-conventions). Existing configurations leave it unmanaged. Omitting it after an import or edit preserves the remote value. Channel lookups also report the value for media channels if Discord returns it. A search can specify its own `tag_setting` without changing the channel. [Create the forum first](docs/resources/forum_channel.md) and add the default in a second apply. An unconfirmed write fails. A failed create can taint the channel. Discard replacement plans and verify the ID, guild and settings. If the forum was never readable, a 404 or missing access alone cannot establish deletion. Only after independently confirming deletion of that exact forum for the original guild and bot, make a protected state backup, use `tofu state rm ADDRESS` or `terraform state rm ADDRESS` for that binding alone, then review a fresh plan. Never force recreation.
- **Channel upgrades** — removing a configured `category`, `topic`, `rtc_region` or both default reaction fields now clears the setting in Discord. Review planned nulls before applying. If a channel was converted in Discord, the old resource type cannot refresh it. Update the resource type and references, back up state, verify the old address with `state rm -dry-run` and detach it with `state rm`. Import the same channel ID into the matching resource (for example, `discord_news_channel` after converting a text channel to an announcement channel). Do not apply between detaching and importing. The first plan can include an in-place update for `sync_perms_with_category = false`. Review all changes before applying.
- **Emoji images** — `discord_local_image` now labels WebP and AVIF correctly. When `discord_emoji` or `discord_application_emoji` has the same decoded bytes in state, applying a corrected media type preserves the emoji ID. New bytes or supplying an image without a stored upload can replace the emoji and break references. Omit the image after import to keep the existing emoji. For compatibility `.apng` keeps its PNG label in `discord_local_image`. Use `discord_local_file` for [APNG stickers](https://docs.discord.com/developers/resources/sticker#create-guild-sticker). Discord’s [emoji upload formats](https://docs.discord.com/developers/resources/emoji#emoji-object-emoji-formats) exclude `image/apng`.
- **Messages and threads** — the configured bot must author managed messages. Mention parsing defaults to disabled when creating or editing a message. Set `allowed_mentions` to enable it selectively. Opting in to Components V2 is permanent and clears incompatible content. Editing poll creation settings replaces the message and loses votes. For thread imports, the channel ID alone does not establish a source message.
- **Forum posts** — if Discord confirms that the starter is missing from an existing bot-owned thread, refresh keeps the last known state with a warning. The post cannot be updated or imported. An explicit destroy rechecks ownership and deletes the whole thread with all replies. To keep a verified thread, replace its configuration with a `removed` block and set `destroy = false`. If the bot cannot verify ownership, refresh can block even this plan. Restore access with the original bot. To leave the thread intact while refresh is blocked, first remove its configuration and back up state. Check the exact address with `state rm -dry-run`, then use `state rm` only to detach that address. Leaving the resource configured can trigger a new post on the next apply. Inspect the remaining thread before creating another post.
- **Invites and webhooks** — new invite lifetimes are limited to seven days. Existing longer lifetimes can remain until replacement. Do not mix the authoritative invite target set with individual target resources. Mark outputs that expose webhook execution URLs as `sensitive = true`.
- **Application metadata** — `discord_application` and its data source report the application’s interaction filter, raw Activity participant limit and eligible OAuth2 scopes. These values are read-only and can be null. Eligibility does not grant consent. The application filter uses `0` to inherit the guild setting and `1` to always scan interactions.
- **Commands and profiles** — use `contexts` on global commands instead of `dm_permission`. An empty `guild_id` still selects global scope. User role restrictions have no effect on application emojis. The command resource retains configured `options_json`. Use the data source to inspect live options. If you manage `integration_types_config`, list all install contexts you want to keep. User-linked role assignments and editing guild command permissions need separate OAuth consent.
- **Account identities** — profile lookups require prior user consent for `application_identities.write`. The provider reads selected fields. The game backend owns link changes and stat updates.
- **Events** — an omitted recurrence rule preserves an existing series. Use `clear_recurrence_rule = true` to remove it. Compare `current_start_time` and `current_end_time` with the configured series anchor. Recreating a stage with `send_start_notification = true` may notify everyone again.
- **Time limits** — member timeouts and incident protections use absolute deadlines. Destroy lets them expire. Set the corresponding deadline to an empty string to lift it explicitly.
- **Lobby event URLs** — `override_event_webhooks_url` can route events containing user messages to a trusted endpoint. Protect state and plans. Imported and unconfigured lobbies omit this URL. Removing the argument stops management and leaves the remote override in place. If Discord omits the field, check `override_event_webhooks_url_verified` and verify delivery separately. The lobby data source requires `include_override_event_webhooks_url = true` to store the URL. [Stage critical lobby changes](docs/resources/lobby.md) and gate dependent resources on confirmation and equality with the intended destination. A failed create can taint the lobby. Discard replacement plans and verify ownership. If the lobby was never readable, a 404 or missing access alone cannot establish expiry. Only after independently confirming expiry or deletion of that exact ID for the original bot and application, make a protected state backup, use `tofu state rm ADDRESS` or `terraform state rm ADDRESS` for that binding alone, then review a fresh plan. Never force recreation.
- **Subscriptions and lobbies** — `discord_test_entitlement` grants premium access until deletion. Only test grants created by the resource can be managed. Preserve private state. Discord may delete unlinked lobbies after five idle minutes. Use `idle_timeout_seconds = 604800` for seven days. The next apply can recreate a lobby with a new ID. [Linked channels](https://docs.discord.com/developers/discord-social-sdk/development-guides/linked-channels#private-channels) give all lobby members access, even to a private channel. The provider prevents edits to existing lobby members with missing or nonzero flags.

</details>

## 📚 Documentation

Per-resource docs live under [`docs/`](docs/), generated from the schema with `make docs` (build + export schema + tfplugindocs).

## 🤝 Contributing

PRs welcome. Conventional Commits required (enforced via commitlint). Husky runs the linters/formatters on `git commit`.

> [!TIP]
> Run `make build && go vet ./...` before pushing — CI will catch what husky missed.

See [CONTRIBUTING.md](CONTRIBUTING.md) for the full workflow.

## 🛣️ Versioning

[Semantic Versioning](https://semver.org/) via [bumpthis](https://github.com/kirchDev/bumpthis) — see [CHANGELOG.md](CHANGELOG.md).

## 📄 License

[MIT](LICENSE) © [Titus Kirch](https://github.com/TitusKirch/) / [IT-Dienstleistungen Titus Kirch](https://kirch.dev)
