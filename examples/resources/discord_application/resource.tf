# This adopts the application selected by the provider's bot token.
data "discord_permission" "bot" {
  allow = ["view_channel", "send_messages"]
}

resource "discord_application" "this" {
  description = "Manage community events and reminders."
  tags        = ["events", "community"]

  # Include every supported installation context. An omitted key can disable
  # that context. Use "1" = {} to accept the current or default user settings.
  # Omit the whole map to leave installation contexts unchanged.
  integration_types_config = {
    "0" = { # Guild install
      oauth2_install_params = {
        scopes      = ["applications.commands", "bot"]
        permissions = data.discord_permission.bot.allow_bits
      }
    }
    "1" = { # User install
      oauth2_install_params = {
        scopes      = ["applications.commands"]
        permissions = "0"
      }
    }
  }
}

# The interaction filter belongs to the application. 0 inherits the guild setting.
output "interaction_filter" {
  value = discord_application.this.explicit_content_filter
}

output "application_id" {
  value = discord_application.this.id
}
