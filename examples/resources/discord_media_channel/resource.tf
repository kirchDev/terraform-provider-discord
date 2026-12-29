resource "discord_media_channel" "gallery" {
  server_id                          = "123456789012345678"
  name                               = "gallery"
  category                           = "234567890123456789"
  topic                              = "Share your media here."
  default_thread_rate_limit_per_user = 10
  rate_limit_per_user                = 30
  default_auto_archive_duration      = 1440
  hide_media_download_options        = true
  default_reaction_emoji_name        = "❤️"
  available_tags = [
    { key = "photo", name = "Photos", emoji_name = "📷" },
    { key = "film", name = "Video" },
  ]
}
