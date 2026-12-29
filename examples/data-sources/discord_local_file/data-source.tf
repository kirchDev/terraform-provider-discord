# Files are read locally and their data URI is stored in Terraform state.
data "discord_local_file" "sound" {
  path = "${path.module}/assets/chime.ogg"
  mime = "audio/ogg"
}
