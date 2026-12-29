data "discord_thread_search" "guides" {
  channel_id  = "123456789012345678"
  tag_ids     = ["234567890123456789"]
  tag_setting = "match_all"
  archived    = false
  limit       = 10
}
