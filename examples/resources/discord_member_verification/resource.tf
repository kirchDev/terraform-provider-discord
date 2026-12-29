# Legacy configuration only. Discord does not publish this route for bots.
# To keep screening enabled, remove the resource from state before deleting
# this configuration and manage the rules in Server Settings.
resource "discord_member_verification" "main" {
  server_id   = "123456789012345678"
  enabled     = true
  description = "Welcome to the server! Please read and agree to the rules."

  form_fields = [
    {
      field_type = "TERMS"
      label      = "Read and agree to the server rules"
      required   = true
      values = [
        "Treat everyone with respect. No harassment, hate speech or discrimination.",
        "No spam or self-promotion without permission.",
        "Keep content safe for work — no NSFW or graphic material.",
        "If you see something against the rules, notify the staff.",
      ]
    },
  ]
}
