data "discord_invite_target_users" "guests" {
  code = "abcdef"
  # Set include_job_status = true to inspect an existing CSV upload job.
}

output "guest_count" {
  value = length(data.discord_invite_target_users.guests.user_ids)
}
