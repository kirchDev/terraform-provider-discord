data "discord_local_image" "avatar" {
  path = "${path.module}/avatar.png"
}

resource "discord_application_bot" "this" {
  username        = "Community Helper"
  avatar_data_uri = data.discord_local_image.avatar.data_uri
}
