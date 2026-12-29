# Use an absolute RFC3339 deadline within the next 28 days.
variable "timeout_until" {
  type = string
}

resource "discord_member_timeout" "pause" {
  server_id                    = "123456789012345678"
  user_id                      = "234567890123456789"
  communication_disabled_until = var.timeout_until
  reason                       = "Temporary moderation action"
}
