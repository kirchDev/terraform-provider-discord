# Add one user to an existing invite and leave all other users untouched.
# Do not configure discord_invite.target_user_ids for this code.
# Removing the last target user may open the link to everyone.
resource "discord_invite_target_user" "guest" {
  code    = "abcdef"
  user_id = "678901234567890123"
}
