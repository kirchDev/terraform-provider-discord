# A forum with two tags.
#
# Every tag carries a `key` you choose. Discord never sees it: it is what lets
# the provider keep the id Discord assigned when you rename a tag, change its
# emoji, toggle `moderated`, reorder the list, or insert another tag above it —
# so posts keep their tags. Pick keys you will not want to change — changing one
# retires that tag and creates a new one with a fresh id, which strips it from
# every post that carried it.
resource "discord_forum_channel" "help" {
  server_id            = "123456789012345678"
  name                 = "help"
  category             = "234567890123456789"
  topic                = "Ask questions and get help."
  default_sort_order   = 0
  default_forum_layout = 1

  # Optional second apply, after checking the new forum ID and guild.
  # default_tag_setting = "match_some"

  # For critical forums, consider lifecycle { prevent_destroy = true }.
  # It blocks planned destruction only while configured. A failed create
  # can still taint the forum. Discard replacement plans and make a
  # protected state backup. Check the ID, guild and live settings. Only if
  # the existing forum was marked in error, run tofu untaint
  # discord_forum_channel.help or terraform untaint discord_forum_channel.help
  # and plan again with refresh enabled.
  #
  # If the first read never succeeds, restore access with the original bot.
  # A 404 or missing permission does not prove deletion. Only after independently
  # confirming deletion of that exact forum for this bot and guild, back up
  # state securely and remove only this binding with tofu state rm
  # discord_forum_channel.help or terraform state rm discord_forum_channel.help.
  # Check a fresh plan before applying. Do not force recreation.

  # Every post must carry at least one tag, so a discord_forum_post into this
  # forum must set `tags`.
  require_tag = true

  available_tags = [
    {
      key       = "unresolved"
      name      = "Unresolved"
      moderated = false
    },
    {
      key       = "resolved"
      name      = "Resolved"
      moderated = true
    },
  ]
}
