# A trusted endpoint may receive lobby messages. Keep the default null to
# leave the URL unmanaged. Removing the argument leaves Discord's value intact.
variable "lobby_event_url" {
  type      = string
  sensitive = true
  default   = null
}

# Create with the default null first. Check the lobby ID and application,
# then supply the trusted URL in a second apply before allowing traffic.
# If routing must be correct from the start, keep traffic off until verified.
# Discord can remove an idle, unlinked lobby after seven days.
resource "discord_lobby" "world" {
  application_id              = "123456789012345678"
  idle_timeout_seconds        = 604800
  override_event_webhooks_url = var.lobby_event_url
  metadata = {
    topic = "World chat"
  }

  # This deliberately blocks dependents for as long as Discord omits the
  # requested URL on a successful read or reports a different destination.
  # A matching POST can satisfy it even if the first GET fails. If a
  # dependent needs a readable lobby, add it in a separate apply after
  # a successful refresh. Test actual webhook delivery separately.
  lifecycle {
    postcondition {
      condition = var.lobby_event_url == null || (
        self.override_event_webhooks_url_verified == true &&
        self.override_event_webhooks_url == var.lobby_event_url
      )
      error_message = "Verify the lobby event destination before using the lobby."
    }
    # Optional while configured. It cannot prevent expiry or a lost binding.
    # prevent_destroy = true
  }
}

# A failed create can taint the lobby. Discard replacement plans and make a
# protected state backup. Check its ID, application and settings. Only if the
# existing lobby was marked in error, run tofu untaint discord_lobby.world
# or terraform untaint discord_lobby.world and plan again with refresh enabled.
#
# If the first read never succeeds, restore access with the original bot.
# A 404 or missing permission does not prove expiry. Only after independently
# confirming expiry or deletion of that exact lobby for this bot and
# application, back up state securely and remove only this binding with
# tofu state rm discord_lobby.world or terraform state rm discord_lobby.world.
# Check a fresh plan before applying. Do not force recreation.

output "lobby_event_url_verified" {
  value = discord_lobby.world.override_event_webhooks_url_verified
}
