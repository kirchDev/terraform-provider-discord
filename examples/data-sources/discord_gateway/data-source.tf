data "discord_gateway" "bot" {}

output "recommended_shards" {
  value = data.discord_gateway.bot.shards
}
