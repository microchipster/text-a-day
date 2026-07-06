# Feedback Learning From Users

Goal:
- use emoji reactions, replies, multiple-choice answers, and typed responses as lightweight feedback signals

Backlog:
- capture reactions and replies for each content stream
- map positive and negative feedback into simple per-item scores
- expose the raw feedback history for analysis
- keep feedback optional so the bot still works when users do nothing
- make sure feedback never causes immediate repetition of the same item

Acceptance:
- the bot remembers how users responded to prior content
- feedback can influence future ranking without breaking the non-repeating guarantee
