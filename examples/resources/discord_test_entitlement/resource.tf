# Explicitly grant premium access to a dedicated test user until destroy.
# Only a user subscription SKU (type 5, flag 256) can be used here.
resource "discord_test_entitlement" "example" {
  application_id = "123456789012345678"
  sku_id         = "234567890123456789"
  owner_id       = "345678901234567890"
  owner_type     = 2
}
