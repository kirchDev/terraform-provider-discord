data "discord_sku_subscriptions" "subscriber" {
  sku_id  = "123456789012345678"
  user_id = "234567890123456789"
  limit   = 25
}
