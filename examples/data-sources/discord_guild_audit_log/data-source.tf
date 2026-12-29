data "discord_guild_audit_log" "recent" {
  server_id = "123456789012345678"
  limit     = 10

  # Optional. Request entries affecting this object independently of the actor.
  # The query fails if Discord returns an entry with no matching target.
  # target_id = "234567890123456789"
}

output "matching_entry_ids" {
  value = [for entry in data.discord_guild_audit_log.recent.entries : entry.id]
}
