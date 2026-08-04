# Quote Corpus Deployment

Quote corpus is deployment-supplied. `text-a-day` does not ship Quotes-500K in
its repository or container image. This keeps dataset licensing review with
each deployer.

Download the dataset from the source you reviewed, place the resulting CSV on
the Matrix host, and point Ansible at that exact file:

```yaml
matrix_bot_text_a_day_quote_corpus_server_path: /matrix/shared/text-a-day/quotes-500k.csv
# Optional: filename inside the bot data directory/container.
matrix_bot_text_a_day_quote_corpus_filename: quotes-500k.csv
```

`server_path` means path on target Matrix host. It is not a Docker path, a
directory, or a glob. Role fails before installation when variable is empty,
file is missing, file is not regular, or file has zero size. Role copies file
to managed data directory using `matrix_bot_text_a_day_quote_corpus_filename`.
Generated bot config reads it inside container at `/data/<filename>`.

Expected CSV contains quote text and author columns. Existing parser accepts
common names such as `quote`/`text` and `author`; retain source CSV unchanged
when possible.

## Source And Attribution

Current community source trail:

- Hugging Face dataset: <https://huggingface.co/datasets/jstet/quotes-500k>
- Kaggle source: <https://www.kaggle.com/datasets/manann/quotes-500k?resource=download>
- Original repository: <https://github.com/ShivaliGoel/Quotes-500K>
- Paper: Goel, S., Madhok, R., & Garg, S. (2018). *Proposing Contextually
  Relevant Quotes for Images*. Advances in Information Retrieval. Springer.
  <https://doi.org/10.1007/978-3-319-76941-7_49>

Review the dataset page, Kaggle terms, original repository, and any included
notices before deployment. Preserve applicable attribution and license notices.
This project does not determine or guarantee licensing for third-party quote
content. Deployer remains responsible for lawful acquisition and use.
