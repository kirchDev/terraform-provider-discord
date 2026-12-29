# Upgrading from v0.11.0

Read this before moving from v0.11.0, or from a build of the `dev` branch, to the next release. No state conversion is needed. The [README](README.md) covers ownership rules that apply to every version.

## Before you upgrade

1. **Secure the workspace.** Pause other writers. Confirm the backend, workspace, provider alias, bot and guild. Take a private, restorable backup of the state. State, backups, saved plans and JSON output can contain secrets.
2. **Match imported onboarding while still on v0.11.0.** That version can send empty lists for omitted `prompts` and `default_channel_ids`, even when the plan shows `(known after apply)`. Reproduce both lists completely, or do not apply. See [Onboarding](#server-onboarding).
3. **Mark webhook outputs as sensitive.** Add only `sensitive = true` to every root output that exposes a webhook execution URL, including a whole `discord_webhook` or `data.discord_webhook` object. Apply that change on its own. Upgrading alone does not protect an old output, and `show` or `state pull` can still print the URL.
4. **Discard saved plans.** Plans made with an older provider must not be applied with the new one.
5. **Refresh the first plan.** Never use `-refresh=false` for the first plan after the upgrade. Some fields have no value, or a different one, in state written by v0.11.0. The apply can then stop with a misleading message that something changed.

## Saved plans and `ignore_changes`

Updates now follow the final plan. Builds from `dev` could send values from the configuration instead, even for a field listed in `ignore_changes`. v0.11.0 could replay an old list over a later change in Discord.

**Check Discord directly if you used `ignore_changes`**, especially after `Provider produced inconsistent result after apply`. The write may have taken effect before the error, and a later empty plan does not rule it out. Upgrading cannot restore earlier values.

Most updates now read the object first and stop before writing if a value covered by the plan has changed. Refresh and review a new plan. For channels this includes the name, `topic`, `category`, `nsfw` and other single settings. An update sends only the settings the plan changes, so a planned rename no longer restores an old topic or moves the channel back. A setting that the plan does change is written even if it was edited in Discord in the meantime.

A configured channel `position` is the exception. Moving one channel can shift others, so an update restores it. Omit `position`, or list it in `ignore_changes`, if channels are sorted in Discord. It is then neither sent nor checked, and state shows a shift only after the next refresh. If an ignored `position` in the configuration equals the saved value, the provider cannot tell that it is ignored and restores it.

Other channel settings missing from the configuration, such as `topic` or `rate_limit_per_user`, are neither sent nor checked. If one changes between plan and apply, the change in Discord is kept, but the CLI can report `Provider produced inconsistent result after apply` once the update has gone out. Refresh and plan again. An omitted `nsfw` counts as a planned `false` and is checked, except on stage channels.

The final read and the write are not atomic. Another edit in between can still be lost, so avoid parallel edits during an apply.

## Channels

A forum now stays in state when Discord answers with a 404 that does not name an unknown channel, and the plan stops instead of proposing a new forum. Destroying a forum that the bot cannot read is refused, so restore access first.

### Permission overwrites

- Setting `permissions` takes over the entire list. **The first plan shows no list of the existing entries it will remove**, and the check for changes since planning starts only with the next update. `permissions = {}` then removes every overwrite. Before taking over a channel, read its overwrites with `data.discord_channel` and declare each one you want to keep.
- Most updates need a readable channel before they write. A failed read then stops even a rename. An edit of a category or stage channel that sets only `name`, or of the voice status alone, can be sent first and report the failed read afterwards. With `ignore_changes = [permissions]`, a change between refresh and apply also stops the update.
- An unrelated edit no longer sends the list.

### Category permission sync

`sync_perms_with_category = true` copies the category's overwrites after a create or an update. If the copy fails, or if Discord did not clearly answer the edit before it, state records `false` and the next plan shows `false → true`.

1. **Check access first.** The channel can already be in the new category with its old, possibly public, permissions. Compare both lists in Discord.
2. Plan again with refresh enabled. Keep `true` to copy the list, or set `false` to skip it. With `-refresh=false` the update can stop because state still holds the old category.
3. After a failed create the resource is tainted. **Do not apply the replacement plan.** It deletes the channel. Verify the ID, guild and type, run `untaint` for that address and plan again.
4. Do not list `sync_perms_with_category` in `ignore_changes`. It hides the pending copy and turns off later copies.
5. If only the final read failed, the copy may already be done. The next apply repeats it with the category's current list.

Older failures can still be recorded as `true`. Only if the copy is still needed, apply `false` and then `true` in two separately reviewed steps. After an import, turning the sync on now verifies the channel and its category before the first write.

### Flags

This covers `is_spoiler_channel`, `require_tag` and `hide_media_download_options`. Use `false` to clear a flag. Omit it or use `null` to stop managing it. If a managed flag changed since planning, the update stops. A channel cannot be both age-restricted and marked as a spoiler.

### Forum and media tags

- Media channels created with v0.11.0 have no saved tag list. Refresh before using that list in `for_each` or `count`.
- Omit `available_tags` or set it to `null` to read Discord's tags without managing them. `[]` removes all tags.
- When adopting an imported list, assign keys first and preserve its order and contents. A later change to an established key creates a new tag ID.
- After **Channel tags changed**, nothing was sent. Add external tags you want to keep to the configuration, using their current keys.

### Incomplete responses

A response without a channel type no longer counts as a text channel. One incomplete row fails the whole `data.discord_channels` read. Restore access and refresh. Never replace the failed list with an empty one that drives `for_each`.

If a create response has no type, the provider reads the channel once. When it cannot confirm a voice, news or stage channel, no binding is saved. Check the reported ID in Discord and import it before applying again.

## Server onboarding

**Breaking: import existing prompts.** If the guild already has prompts and the resource has no state, import it by guild ID before supplying a non-empty `prompts` list. Otherwise the create stops before writing.

- Omitting `prompts` or `default_channel_ids`, or setting either to `null`, now keeps that list in Discord. `prompts = []` removes all prompts and options. `default_channel_ids = []` clears the default channels when Discord permits it. An explicit list must contain every entry you want to keep.
- `enabled` and `mode` still default to `false` and `0`. Set both to retain other values.
- An import uses Discord IDs as keys. Keys must be unique and non-empty. To introduce readable keys, change only the keys first, in the same order and with the same titles. Option IDs matter for members' existing selections.
- An unknown key, list or title can defer an ID until apply. Write each object of a known list in HCL and use expressions for its fields. A wholly unknown object such as `prompts = [terraform_data.x.output]` fails validation.

**Review the first plan for title changes.** v0.11.0 matched entries by position. After an edit in Discord it could save your key on a different entry. A new title on an entry you did not edit is a sign of that. Import again as described below.

### Recover duplicate or wrong keys

The provider stops on duplicate keys, including during destroy and with `-refresh=false`. If the mapping is unclear, stop. Otherwise, with exclusive access to the workspace and the exact address and guild ID verified:

```sh
umask 077
backup_dir=$(mktemp -d) || exit 1
terraform state pull > "$backup_dir/before-onboarding.json" || exit 1
terraform state rm -dry-run 'discord_server_onboarding.demo'
```

Move the backup to a permanent private location, since temporary directories can be cleared. Check that the dry run lists only the intended instance. Temporarily omit both lists from the configuration and match the current `enabled` and `mode`. Do not apply between the next two commands. For OpenTofu, use `tofu` in place of `terraform`.

```sh
terraform state rm 'discord_server_onboarding.demo' &&
terraform import 'discord_server_onboarding.demo' '223344556677889900' &&
terraform plan -detailed-exitcode
```

Verify that all prompt and option IDs are present as keys. Restore the lists and readable keys in a separate reviewed change. An import cannot recover deleted entries.

## Welcome screen

An omitted or `null` `welcome_channels` leaves the channels in Discord. `[]` clears them. When a channel changes, Discord receives the entire planned list. An imported screen with `enabled` omitted no longer plans an update on every run.

## Roles and guild settings

After earlier updates with `ignore_changes`, check:

- the permissions actually granted to affected roles, especially **Administrator**, and their position, display and mention settings
- the guild's verification level, explicit content filter, invitation pause, join raid alerts, Community and discovery settings
- both guilds, if you ignored `discord_managed_server.server_id`. A build from `dev` could modify the configured guild while reading the one in state

An ignored field stays ignored. Include each correction explicitly in a new plan. Removing a legacy role `description` updates state only. When switching from `color` to `colors`, include every gradient component you want to keep.

## AutoMod rules

- **The first plan needs a refresh.** v0.11.0 stored `mention_total_limit = 0` for rules without a mention trigger. An apply from a plan with `-refresh=false` then stops with `mention_total_limit changed since planning`, although nothing changed.
- An edit sends only the changed fields. Changing a trigger setting sends its known sibling settings together.
- If Discord reports a conflicting edit, the provider stops before writing. An exemption added between that read and the write is still lost when the same list is being changed.
- If the values read back differ from the plan, inspect the reported fields before retrying. The write may have taken effect.

## Messages and forum posts

Older edits could leave `files` out of sync, or remove attachments with `ignore_changes = [files]`. Compare the attachment IDs in Discord with `attachments` in state before editing existing posts. Missing files need a new upload from a trusted copy.

Omit `files` to leave attachments alone. `files = []` removes all of them. Use existing IDs to retain files in a replacement list. Reopening a thread, editing its starter and changing thread settings are separate requests. After an interrupted edit, check which of them took effect before retrying.

## Applications

Review installation contexts, OAuth2 scopes, permission strings, tags, event subscriptions, URLs and limited intents in Discord.

When managing `integration_types_config`, list every context to keep. The map needs one or two entries. Use `{}` as a context value to accept its current or default OAuth2 settings. Omitting an existing context may disable it. The provider checks the saved contexts after an update, not when it first adopts the application, so run another plan after adoption. Use an empty set only to clear tags or event types, and an empty URL string only to clear that URL.

## Lobbies and lobby members

If a build from `dev` ignored `lobby_id` or `user_id` on `discord_lobby_member`, **check both the planned and the configured membership**. The configured user could be added to a different lobby, and state could keep the wrong ID with an empty plan. Review linked channel access before correcting it.

Omit `metadata` to leave it unmanaged. Use `{}` only to clear it. An explicit map must include every key to keep. A member update now requires a confirmed membership.

Removing `override_event_webhooks_url` stops management and leaves the remote destination in place. If the event URL in Discord changed since planning, a planned URL change now stops before writing.

## Bot profiles and soundboard

If a build from `dev` ignored `discord_guild_bot_profile.server_id`, compare the guild ID in state with the intended guild and check the bot's profile in both. An update could edit the configured guild and store its ID.

For `discord_soundboard_sound`, `emoji_id` and `emoji_name` form one choice. Do not list only one of them in `ignore_changes` while changing the other. The plan warns and the update stops before writing. To change the emoji, manage both and configure only the desired kind. `emoji_name = ""` removes the emoji.
