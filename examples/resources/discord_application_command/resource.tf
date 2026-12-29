data "discord_application" "this" {}

# A global command for server installations, usable in guilds and bot DMs.
# Legacy guild_id = "" also selects the global scope. Removing the empty
# value keeps the command ID. Use contexts instead of dm_permission.
# Omit localization maps to leave external translations unmanaged. Removing
# a previously configured map clears its translations.
resource "discord_application_command" "upload" {
  application_id            = data.discord_application.this.id
  name                      = "upload"
  name_localizations        = { de = "hochladen" }
  description               = "Upload a file"
  description_localizations = { de = "Eine Datei hochladen" }
  contexts                  = [0, 1]
  integration_types         = [0]

  options_json = jsonencode([{
    type        = 11 # ATTACHMENT
    name        = "file"
    description = "An image or PDF"
    required    = true
    file_types  = ["image", ".pdf"]
  }])
}

# Guild commands cannot run in bot DMs. The provider omits contexts,
# integration_types and dm_permission from guild requests and warns if set.
resource "discord_application_command" "ping" {
  application_id = data.discord_application.this.id
  guild_id       = "123456789012345678"
  name           = "ping"
  description    = "Replies with pong."
}

# Apps with Activities enabled get a default Launch command. Import it before
# managing its handler. Only one global primary entry point can exist.
# resource "discord_application_command" "launch" {
#   application_id = data.discord_application.this.id
#   name           = "launch"
#   description    = "Open the Activity"
#   type           = 4
#   handler        = 2 # Discord launches the Activity
# }
