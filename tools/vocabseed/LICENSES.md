# Licences

This directory contains code and generated data with **different** licences.
Read this before redistributing `fixtures/vocab_pool.csv`.

## Code

`build.py`, `wordnet_source.py`, `corpus_source.py`, and `scoring.py` are part of
text-a-day and are licensed under the GNU Affero General Public License v3.0 or
later (AGPL-3.0-or-later). See the repository `LICENSE`.

The generated CSV is **not** AGPL. It is a compilation of WordNet material and
public-domain quotations, governed by the notices below.

## WordNet 3.0

Definitions, synonyms, antonyms, semantic fields, and part-of-speech data in
`fixtures/vocab_pool.csv` are derived from WordNet 3.0.

```text
WordNet Release 3.0

This software and database is being provided to you, the LICENSEE, by
Princeton University under the following license.  By obtaining, using
and/or copying this software and database, you agree that you have
read, understood, and will comply with these terms and conditions.:

Permission to use, copy, modify and distribute this software and
database and its documentation for any purpose and without fee or
royalty is hereby granted, provided that you agree to comply with
the following copyright notice and statements, including the disclaimer,
and that the same appear on ALL copies of the software, database and
documentation, including modifications that you make for internal
use or for distribution.

WordNet 3.0 Copyright 2006 by Princeton University.  All rights reserved.

THIS SOFTWARE AND DATABASE IS PROVIDED "AS IS" AND PRINCETON
UNIVERSITY MAKES NO REPRESENTATIONS OR WARRANTIES, EXPRESS OR
IMPLIED.  BY WAY OF EXAMPLE, BUT NOT LIMITATION, PRINCETON
UNIVERSITY MAKES NO REPRESENTATIONS OR WARRANTIES OF MERCHANT-
ABILITY OR FITNESS FOR ANY PARTICULAR PURPOSE OR THAT THE USE
OF THE LICENSED SOFTWARE, DATABASE OR DOCUMENTATION WILL NOT
INFRINGE ANY THIRD PARTY PATENTS, COPYRIGHTS, TRADEMARKS OR
OTHER RIGHTS.

The name of Princeton University or Princeton may not be used in
advertising or publicity pertaining to distribution of the software
and/or database.  Title to copyright in this software, database and
any associated documentation shall at all times remain with
Princeton University and LICENSEE agrees to preserve same.
```

WordNet is distributed by the Princeton University WordNet project:
<https://wordnet.princeton.edu/>. The archive used here is the NLTK data mirror,
pinned by SHA-256 in `sources.json`.

**Practical requirement:** include the notice above, or a link to this file, in
any distribution of the CSV or a derivative dataset.

## Project Gutenberg examples

The `example` column contains one short sentence per word, drawn from
public-domain works distributed by Project Gutenberg. The generator downloads
those texts locally but does **not** redistribute them; only a single quoted
sentence and the work's title/author are stored, for attribution.

Project Gutenberg is a registered trademark of the Project Gutenberg Literary
Archive Foundation. This project is not affiliated with or endorsed by it.
Verify public-domain status in your jurisdiction before redistributing the
example sentences at scale.

## wordfreq (optional build dependency)

`wordfreq` is used at build time only, when installed, to compute a coarse
general-English frequency band. No wordfreq data is copied into the CSV; only a
derived integer from 1 to 10 is stored.

* Code: Apache-2.0.
* Data: aggregated from multiple sources with their own terms; see the
  `wordfreq` documentation for the current list.
* Project: <https://github.com/rspeer/wordfreq>

Because the dependency is optional, builds without it remain reproducible but
produce different frequency bands and therefore a different ranking.

## Suggested attribution block

If you publish an app or dataset built on this seed:

```text
Vocabulary seed derived from WordNet 3.0 (Princeton University WordNet,
wordnet.princeton.edu) and public-domain texts from Project Gutenberg.
Generated with tools/vocabseed from text-a-day.
```
