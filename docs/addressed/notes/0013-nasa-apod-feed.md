# NASA APOD Feed

Goal:
- add NASA image of the day posting with caption and metadata preservation

Backlog:
- fetch the APOD payload and image assets
- choose the correct Matrix media event shape for image plus caption
- store the APOD date and URL as a dedupe key
- avoid reposting the same image once it has been shown
- make the room output readable even when the image fetch fails

Acceptance:
- the daily APOD post is media-rich and not repeated
- failures degrade to a useful text fallback
