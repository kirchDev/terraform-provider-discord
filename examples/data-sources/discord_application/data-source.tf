data "discord_application" "this" {}

output "application_id" {
  value = data.discord_application.this.id
}

output "application_flags" {
  value = data.discord_application.this.flags_new
}

output "eligible_oauth2_scopes" {
  value = data.discord_application.this.eligible_oauth2_scopes
}

output "activity_max_participants" {
  value = data.discord_application.this.max_participants
}

output "interaction_filter" {
  value = data.discord_application.this.explicit_content_filter
}

output "bot_id" {
  value = data.discord_application.this.bot_id
}
