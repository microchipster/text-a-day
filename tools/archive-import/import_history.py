#!/usr/bin/env python3
# SPDX-FileCopyrightText: 2026 Slavi Pantaleev
# SPDX-License-Identifier: AGPL-3.0-or-later
"""Offline importer for text-a-day historical bot posts.

Reads exported bot output only (legacy XML cache, quod_history, an iamb event
NDJSON export, and deployed state.json snapshots). Never reads user messages.
Writes a local SQLite history.db for the runtime archive fallback.
"""
import argparse
import glob
import hashlib
import json
import os
import re
import sqlite3
import sys
import xml.etree.ElementTree as ET
from datetime import datetime, timezone

SCHEMA = """
CREATE TABLE IF NOT EXISTS posts (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    stream_id TEXT NOT NULL,
    posted_at TEXT NOT NULL,
    item_id TEXT NOT NULL,
    title TEXT NOT NULL DEFAULT '',
    body TEXT NOT NULL DEFAULT '',
    messages_json TEXT NOT NULL DEFAULT '[]',
    metadata_json TEXT NOT NULL DEFAULT '{}',
    source TEXT NOT NULL,
    source_ref TEXT NOT NULL DEFAULT '',
    content_fingerprint TEXT NOT NULL,
    quote_key TEXT NOT NULL DEFAULT '',
    UNIQUE(stream_id, posted_at, content_fingerprint)
);
CREATE INDEX IF NOT EXISTS idx_posts_stream_posted ON posts(stream_id, posted_at);
CREATE INDEX IF NOT EXISTS idx_posts_quote_key ON posts(quote_key);
"""

def norm_text(value):
    value = (value or "").lower()
    value = re.sub(r"[^a-z0-9]+", " ", value)
    return " ".join(value.split())

def quote_key(quote, author):
    return norm_text(quote) + "|" + norm_text(author)

def fingerprint(stream_id, title, body, messages):
    parts = [stream_id, norm_text(title), norm_text(body)]
    parts += [norm_text(m) for m in (messages or [])]
    return hashlib.sha256("\n".join(parts).encode()).hexdigest()

def parse_quoted_line(line):
    line = line.strip()
    if len(line) >= 2 and line[0] == '"' and line[-1] == '"':
        return line[1:-1].strip()
    return line

def iso_from_date(day, hour=9, minute=0, second=0):
    return datetime(day.year, day.month, day.day, hour, minute, second, tzinfo=timezone.utc).isoformat().replace("+00:00", "Z")

class Archive:
    def __init__(self, path):
        if os.path.exists(path):
            os.remove(path)
        self.conn = sqlite3.connect(path)
        self.conn.executescript(SCHEMA)
        self.inserted = 0

    def add(self, stream_id, posted_at, item_id, title="", body="", messages=None, metadata=None, source="", source_ref="", quote=None, author=None):
        messages = messages or []
        metadata = metadata or {}
        fp = fingerprint(stream_id, title, body, messages)
        qk = quote_key(quote or "", author or "") if stream_id == "quote-of-the-day" else ""
        cur = self.conn.execute(
            """INSERT OR IGNORE INTO posts
            (stream_id, posted_at, item_id, title, body, messages_json, metadata_json, source, source_ref, content_fingerprint, quote_key)
            VALUES (?,?,?,?,?,?,?,?,?,?,?)""",
            (stream_id, posted_at, item_id, title, body, json.dumps(messages, ensure_ascii=False),
             json.dumps(metadata, ensure_ascii=False), source, source_ref, fp, qk),
        )
        if cur.rowcount:
            self.inserted += 1
        return cur.rowcount

    def close(self):
        self.conn.commit()
        self.conn.close()

def import_quod(archive, path):
    if not path or not os.path.exists(path):
        return
    lines = open(path, encoding="utf-8", errors="replace").read().splitlines()
    starts = [i for i, line in enumerate(lines) if re.match(r"^\d\d/\d\d/\d{4}$", line.strip())]
    for n, start in enumerate(starts):
        end = starts[n + 1] if n + 1 < len(starts) else len(lines)
        date_s = lines[start].strip()
        try:
            day = datetime.strptime(date_s, "%m/%d/%Y").date()
        except ValueError:
            continue
        rec = [x.strip() for x in lines[start + 1:end] if x.strip()]
        if len(rec) < 2:
            continue
        quote = parse_quoted_line(rec[0])
        author = parse_quoted_line(rec[1])
        if not quote or not author:
            continue
        posted_at = iso_from_date(day, 9, 15 + n % 30)
        body = f"“{quote}”\n\n— {author}"
        archive.add(
            "quote-of-the-day", posted_at, f"quod-{day.isoformat()}-{hashlib.sha1((quote+author).encode()).hexdigest()[:10]}",
            title=author, body=body, metadata={"author": author, "quote": quote, "origin": "quod_history"},
            source="quod_history", source_ref=f"{path}:{start+1}", quote=quote, author=author,
        )

def import_xml_cache(archive, root):
    if not root or not os.path.isdir(root):
        return
    for path in sorted(glob.glob(os.path.join(root, "*", "*", "*.html")) + glob.glob(os.path.join(root, "*", "*", "*.xml"))):
        rel = os.path.relpath(path, root).split(os.sep)
        if len(rel) < 3:
            continue
        try:
            day = datetime(int(rel[0]), int(rel[1]), int(os.path.splitext(rel[2])[0]), tzinfo=timezone.utc).date()
        except ValueError:
            continue
        try:
            tree = ET.parse(path)
        except Exception:
            continue
        root_el = tree.getroot()
        text_el = root_el.find("text")
        if text_el is None:
            continue
        def field(name):
            el = text_el.find(name)
            return (el.text or "").strip() if el is not None else ""
        title = field("title")
        author = field("author")
        content = field("content")
        header = field("header")
        resume = field("resume")
        origin = field("origin")
        if not content:
            continue
        metadata = {"author": author, "title": title, "origin": origin, "day": field("day"), "moddate": field("modDate")}
        body_parts = []
        details = [("Moddate", field("modDate")), ("Day", field("day")), ("Author", author), ("Period", field("period")),
                   ("Birth", field("birth")), ("Death", field("death")), ("Lang", field("lang")), ("Category", field("category")),
                   ("Title", title), ("Origin", origin), ("Publishday", field("publishDay"))]
        details = [f"{k}: {v}" for k, v in details if v]
        if details:
            body_parts.append("---------------- Details -----------------\n\n" + "\n".join(details))
        if resume:
            body_parts.append("----------------- Resume -----------------\n\n" + resume)
        if header:
            body_parts.append("----------------- Header -----------------\n\n" + header)
        body_parts.append("---------------- Content -----------------\n\n" + content)
        for other in root_el.findall("otherText"):
            aid = other.findtext("applicationId") or ""
            if aid == "1":
                continue
            # Legacy otherText entries were auxiliary metadata, not bot messages.
        body = "\n\n".join(body_parts)
        archive.add(
            "text-a-day", iso_from_date(day, 9, 0), f"legacy-xml-{day.isoformat()}-{field('id')}",
            title=title, body=body, metadata=metadata, source="legacy_xml_cache", source_ref=path,
        )

def strip_fence(body):
    body = body.strip()
    if body.startswith("```"):
        body = body[3:].lstrip("\n")
    if body.endswith("```"):
        body = body[:-3].rstrip()
    return body.strip()

def classify(body):
    stripped = body.lstrip()
    if stripped.startswith("```") and "Quote of the day" in body[:160]:
        return "quote"
    if re.search(r"(?m)^WORD\s*:", body) or stripped.startswith("```\nWORD"):
        return "word"
    if "Quote of the day" in body[:120]:
        return "quote"
    if body.startswith("Text of the day:") or re.match(r"^Text of the day\s*:", stripped):
        return "text"
    if stripped.startswith("```") and re.search(r"(?m)^id:\s*\d+", stripped[:200]):
        return "text"
    if "AI Summary" in body[:160]:
        return "summary"
    return "other"

def parse_iamb_word(body):
    clean = strip_fence(body)
    m = re.search(r"(?ms)^WORD\s*:\s*(.*?)\s*^MEANING\s*:\s*(.*?)\s*^SENTENCE\s*:\s*(.*)$", clean)
    if not m:
        return None
    word = " ".join(m.group(1).split()).strip().lower()
    meaning = " ".join(m.group(2).split()).strip()
    sentence = " ".join(m.group(3).split()).strip()
    if not word:
        return None
    return word, meaning, sentence

def parse_iamb_quote(body):
    clean = strip_fence(body)
    clean = re.sub(r"(?is)^\s*Quote of the day:\s*", "", clean).strip()
    m = re.search(r"(?m)\s+(?:--|—)\s*([^\n]+)$", clean)
    author = ""
    if m:
        author = m.group(1).strip()
        quote = clean[:m.start()].strip()
    else:
        quote = clean.strip()
    quote = quote.strip().strip('"').strip()
    return quote, author

def parse_iamb_text(body):
    clean = body.strip()
    if clean.startswith("```"):
        clean = clean[3:].lstrip("\n")
    if clean.endswith("```"):
        clean = clean[:-3].rstrip()
    clean = re.sub(r"(?is)^Text of the day:\s*", "", clean).strip()
    fields = {}
    for key in ("id", "moddate", "day", "author", "period", "birth", "death", "lang", "category", "title", "origin", "publishday"):
        m = re.search(rf"(?im)^{key}\s*:\s*(.*)$", clean)
        if m:
            fields[key] = m.group(1).strip()
    return clean, fields

def import_iamb(archive, path):
    if not path or not os.path.exists(path):
        return
    events = []
    with open(path, encoding="utf-8", errors="replace") as fh:
        for line in fh:
            try:
                ev = json.loads(line)
            except Exception:
                continue
            if ev.get("sender") != "@textbookbot:inzcloud.net" or ev.get("type") != "m.room.message":
                continue
            body = ev.get("content", {}).get("body", "")
            ts = ev.get("origin_server_ts")
            if not isinstance(ts, (int, float)) or not body.strip():
                continue
            events.append((ts, body, ev.get("event_id", "")))
    events.sort(key=lambda x: x[0])

    def flush_text(group):
        if not group:
            return
        first_ts = group["first_ts"]
        posted = datetime.fromtimestamp(first_ts / 1000.0, tz=timezone.utc).isoformat().replace("+00:00", "Z")
        title = group["fields"].get("title", "")
        meta = dict(group["fields"])
        meta["origin"] = "iamb_archive"
        body = "\n\n".join(group["parts"]).strip()
        if group["summary"]:
            meta["summary"] = group["summary"]
            body = body + "\n\n--------------- AI Summary ---------------\n\n" + group["summary"]
        archive.add("text-a-day", posted, group["item_id"], title=title, body=body,
                    metadata=meta, source="iamb_unparjour", source_ref=group["source_ref"])

    current = None
    current_key = None
    seen_text_ids = set()
    for ts, body, event_id in events:
        posted = datetime.fromtimestamp(ts / 1000.0, tz=timezone.utc).isoformat().replace("+00:00", "Z")
        kind = classify(body)
        if kind == "word":
            flush_text(current); current = None; current_key = None
            parsed = parse_iamb_word(body)
            if not parsed:
                continue
            word, meaning, sentence = parsed
            meta = {"word": word, "meaning": meaning, "definition": meaning, "sentence": sentence, "origin": "iamb_archive"}
            body_text = meaning + ("\n\n" + sentence if sentence else "")
            archive.add("word-of-the-day", posted, f"iamb-word-{ts}-{word}", title=word, body=body_text,
                        metadata=meta, source="iamb_unparjour", source_ref=event_id or str(ts))
        elif kind == "quote":
            flush_text(current); current = None; current_key = None
            quote, author = parse_iamb_quote(body)
            if not quote or not author:
                continue
            body_text = f"“{quote}”\n\n— {author}"
            archive.add("quote-of-the-day", posted, f"iamb-quote-{ts}-{hashlib.sha1((quote+author).encode()).hexdigest()[:8]}",
                        title=author, body=body_text, metadata={"author": author, "quote": quote, "origin": "iamb_archive"},
                        source="iamb_unparjour", source_ref=event_id or str(ts), quote=quote, author=author)
        elif kind == "text":
            clean, fields = parse_iamb_text(body)
            # Later-format posts have a "Text of the day:" label; older posts start with ``` id:.
            # Treat each text start as a new item unless it is a continuation of the same id within minutes.
            item_key = (fields.get("id", ""), fields.get("day", ""))
            if current is not None and item_key != ("", "") and item_key == current_key and ts - current["last_ts"] <= 24 * 3600 * 1000:
                current["parts"].append(clean)
                current["last_ts"] = ts
                current["fields"].update({k: v for k, v in fields.items() if v})
                continue
            flush_text(current)
            if item_key != ("", "") and item_key in seen_text_ids:
                current = None
                current_key = None
                continue
            if item_key != ("", ""):
                seen_text_ids.add(item_key)
            current = {"first_ts": ts, "last_ts": ts, "parts": [clean], "fields": fields, "summary": "",
                       "item_id": f"iamb-text-{ts}-{fields.get('id','')}", "source_ref": event_id or str(ts)}
            current_key = item_key
        elif current is not None and ts - current["last_ts"] <= 10 * 60 * 1000 and kind in ("summary", "other"):
            chunk = body.strip()
            if kind == "summary":
                current["summary"] = chunk
            else:
                current["parts"].append(chunk)
            current["last_ts"] = ts
    flush_text(current)

def import_state(archive, path, source_name):
    if not path or not os.path.exists(path):
        return
    try:
        snap = json.load(open(path, encoding="utf-8"))
    except Exception:
        return
    selections = snap.get("selections", [])
    if isinstance(selections, dict):
        selections = list(selections.values())
    for rec in selections:
        if not isinstance(rec, dict) or rec.get("status") not in (None, "shown"):
            continue
        stream_id = rec.get("stream_id")
        if stream_id not in ("text-a-day", "quote-of-the-day", "word-of-the-day"):
            continue
        posted = rec.get("shown_at") or rec.get("selected_at")
        if not posted:
            continue
        title = rec.get("title", "") or ""
        body = rec.get("body", "") or ""
        messages = rec.get("messages") or []
        metadata = rec.get("metadata") or {}
        if not body and messages:
            body = "\n\n".join(messages)
        if not body:
            continue
        quote = metadata.get("quote", "")
        author = metadata.get("author", "") or title
        archive.add(stream_id, posted, rec.get("item_id") or "", title=title, body=body,
                    messages=messages, metadata=metadata, source=source_name,
                    source_ref=os.path.basename(path), quote=quote, author=author)

def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--out", required=True)
    ap.add_argument("--quod-history")
    ap.add_argument("--xml-cache")
    ap.add_argument("--iamb-export")
    ap.add_argument("--state", action="append", default=[], help="path to deployed state.json snapshot")
    args = ap.parse_args()
    archive = Archive(args.out)
    import_quod(archive, args.quod_history)
    import_xml_cache(archive, args.xml_cache)
    import_iamb(archive, args.iamb_export)
    for i, path in enumerate(args.state):
        import_state(archive, path, f"state_snapshot_{i}")
    archive.close()
    print(json.dumps({"out": args.out, "inserted": archive.inserted}))

if __name__ == "__main__":
    main()
