data "discord_application" "this" {}

data "discord_local_image" "logo" {
  path = "${path.module}/logo.png"
}

resource "discord_application_emoji" "logo" {
  application_id = data.discord_application.this.id
  name           = "company_logo"
  image_data_uri = data.discord_local_image.logo.data_uri
}
