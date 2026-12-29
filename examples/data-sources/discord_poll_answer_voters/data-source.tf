data "discord_poll_answer_voters" "yes" {
  channel_id = "123456789012345678"
  message_id = "234567890123456789"
  answer_id  = 1
}
