# A pinned-style rules embed. Author it as a specific bot by pointing the resource
# at an aliased provider (a bot can only edit its own messages).
resource "discord_message" "rules" {
  channel_id = "123456789012345678"

  embeds = [
    {
      title       = "Server Rules"
      description = "Please read and follow the rules below."
      color       = 5793266 # blurple, as a decimal integer
      timestamp   = "2026-06-26T14:48:00+02:00"
      footer_text = "Last updated"

      fields = [
        { name = "1. Respect", value = "Treat everyone with respect." },
        { name = "2. No spam", value = "No unsolicited ads or self-promotion." },
      ]
    },
  ]
}

# Authoring as a specific bot via an aliased provider:
#
#   resource "discord_message" "rules" {
#     provider   = discord.community
#     channel_id = "123456789012345678"
#     content    = "Welcome!"
#   }

# A separate message using Components V2. This setting is irreversible.
resource "discord_message" "help" {
  channel_id             = "123456789012345678"
  is_components_v2       = true
  suppress_notifications = true

  components_json = jsonencode([
    { type = 10, content = "## Getting started" },
    {
      type = 24
      items = [{
        label      = "Where should I ask a question?"
        components = [{ type = 10, content = "Open a post in the help forum." }]
      }]
    }
  ])
}

# Changing poll inputs replaces the message and loses existing votes.
resource "discord_message" "availability" {
  channel_id = "123456789012345678"
  poll = {
    question = "Which time works for the meetup?"
    answers = [
      { text = "Morning", emoji_name = "🌅" },
      { text = "Evening", emoji_name = "🌆" },
    ]
    duration_hours    = 48
    allow_multiselect = true
  }
}
