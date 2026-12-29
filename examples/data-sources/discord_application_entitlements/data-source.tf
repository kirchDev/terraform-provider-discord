data "discord_application_entitlements" "subscriber" {
  application_id  = "123456789012345678"
  user_id         = "234567890123456789"
  sku_ids         = ["345678901234567890"]
  exclude_ended   = true
  exclude_deleted = true
  limit           = 25
}
