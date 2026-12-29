data "discord_servers" "all" {
  with_counts = true
}

output "guild_names" {
  value = { for guild in data.discord_servers.all.servers : guild.id => guild.name }
}
