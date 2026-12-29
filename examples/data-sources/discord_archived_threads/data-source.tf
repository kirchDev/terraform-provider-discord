data "discord_archived_threads" "joined" {
  channel_id = "123456789012345678"
  visibility = "joined_private"
}
