# Supply a fixed RFC3339 time no more than 24 hours ahead.
variable "resume_invites_at" {
  type = string
}

resource "discord_guild_incident_actions" "pause_invites" {
  server_id              = "123456789012345678"
  invites_disabled_until = var.resume_invites_at
  # The direct-message setting stays unmanaged.
}
