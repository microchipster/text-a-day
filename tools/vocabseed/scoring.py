"""Candidate filtering and ranking for the vocab seed.

Goal: a *practical literary* pool, not a dictionary dump.
  * single base-form words only, no proper nouns, no numerals
  * no domain jargon (medicine, law, computing, taxonomy, ...)
  * no transparent derivations ("-ness", "-ly", "the quality of being")
  * general frequency kept in a usable band (wordfreq zipf ~1.2-3.3)
  * literary attestation rewarded, obscurity punished
"""

from __future__ import annotations

import math
import re
from dataclasses import dataclass, field

from wordnet_source import Lemma, Synset

VOWELS = set("aeiouy")

# Glosses that reveal a technical, taxonomic, biographical, or place entry.
JARGON_PATTERNS = [
    r"\bgenus\b", r"\bspecies\b", r"\bgenera\b", r"\bchemical element\b",
    r"\bchemical compound\b", r"\bchemical symbol\b", r"\bisotope\b",
    r"\bSI unit\b", r"\bunit of (measure|measurement|length|mass|time|volume)\b",
    r"\bprogramming language\b", r"\bsoftware\b", r"\balgorithm\b", r"\bdata structure\b",
    r"\benzyme\b", r"\bprotein\b", r"\bgene\b", r"\bhormone\b", r"\bchromosome\b",
    r"\bdisease\b", r"\binfection\b", r"\bsyndrome\b", r"\btumou?r\b", r"\banatomical\b",
    r"\bbotanical\b", r"\bzoological\b", r"\bmineral\b", r"\bgeological\b",
    r"\bgrammatical\b", r"\bphoneme\b", r"\bmorpheme\b", r"\bsyntax\b",
    r"\bmathematical\b", r"\bgeometric(al)?\b", r"\btheorem\b",
    r"\bcurrency\b", r"\bmonetary unit\b", r"\babbreviation\b", r"\binitialism\b",
    r"\bacronym\b", r"\bletter of the\b", r"\bsymbol for\b", r"\bfirst letter\b",
    r"\bdevice for\b", r"\bmachine for\b", r"\btool for\b", r"\bwarship\b",
    # people, places, dynasties, myths, battles
    r"\b(a|an) (native|inhabitant|resident) of\b",
    r"\bmember of (the|a) (tribe|people|nation|dynasty)\b",
    r"\b(a|an) (city|town|village|river|county|state|district|province|island) (in|of|on)\b",
    r"\b(battle|siege|war|treaty|council) of\b",
    r"\b(Greek|Roman|Norse|Egyptian|Hindu|Christian|Jewish|Muslim|Buddhist|Celtic) (mythology|god|goddess|deity|hero)\b",
    r"\bthe (king|queen|emperor|empress|prince|princess|duke|duchess|count|countess|saint|pope|bishop|tsar|pharaoh) (of|who)\b",
    r"\b(a|an) (king|queen|emperor|empress|prince|princess|duke|general|admiral|artist|painter|writer|poet|novelist|playwright|politician|philosopher|scientist|mathematician|composer) (of|who|born)\b",
    r"\bsomeone versed in\b", r"\bmember of the .* people\b",
    r"\b(inflammation|spinal|joint|muscle|nerve|blood cell|tissue|organ|therapy|surgical|clinical|diagnos|symptom|bacteria|virus|fungus|parasite|enzym)\w*\b",
    r"\b(hypothyroid\w*|thyroid|gland|ossicle|eardrum|vertebra|artery|vein|brain|lung|liver|kidney|stomach|intestine|skin)\b",
    r"\b(radioactive|molecule|atom|electron|proton|neutron|laboratory|apparatus)\b",
    r"\b(cooking|culinary|recipe|dish|sauce|oven|fry|bake|boil|roast|steak)\b",
    r"\b(a|the) (study|science|branch) of\b",
    r"\b(an?|the) (instrument|apparatus|device|machine|tool|implement) (for|used)\b",
    r"\b(an?|the) (amount|quantity|number) of\b",
    r"\b(drug|medication|antibiotic|antidepressant|sedative|anaesthetic|anesthetic|inhibitor)\b",
    r"\b(graphical record|recording instrument|tracing descent|navel)\b",
    r"\b(cell nucleus|degenerative|curved like|situated at an?)\b",
    r"\b(electricity|chemical action|heart|blood|astronomy|physics|prosody|"
    r"anthropology|sexual characteristics|form of a word|skin)\b",
    r"\b(metals?|forge|weld|solder|typograph|print(ed|ing)? in|entomologist|collector of)\b",
    r"\b(1[0-9]{3}|20[0-9]{2})\b",  # dates
]

# Transparent derivations: low value for a vocabulary app.
DERIVATION_GLOSS = [
    r"^in a .* manner$", r"^in an .* manner$", r"^in a way that",
    r"^the quality of (being )?", r"^the state of being",
    r"^the act of", r"^an act of", r"^the process of", r"^an instance of",
    r"^the position of", r"^the office of", r"^the state of being",
    r"^of or relating to", r"^of or pertaining to",
    r"^relating to", r"^relating or belonging to", r"^pertaining to",
    r"^used of (persons|people)", r"^a pronunciation of", r"^pronunciation of",
]

HARD_JARGON = re.compile(
    r"\((law|nautical|medicine|medical|botany|zoology|chemistry|geometry|"
    r"grammar|heraldry|pathology|anatomy|psychiatry|logic|mathematics|printing|"
    r"typography|linguistics|computing|finance|commerce|sports|baseball|cricket|"
    r"golf|of a (ship|soil|plant|animal))\)|"
    r"\(usually followed by|"
    r"\b(purulent|rabies|murrain|lesion|ulcer|carcinoma)\b|"
    r"\b(disease|infection|infestation) of\b|"
    r"\bfry\b|\bdefining a word\b",
    re.I,
)

HARD_TERMS = re.compile(
    r"\b(electricity|chemical action|heart|blood|astronomy|physics|prosody|"
    r"anthropology|sexual characteristics|form of a word|skin|metals?|forge|"
    r"weld|solder|typograph|entomologist|purulent|rabies|murrain|lesion|ulcer|"
    r"carcinoma|disease|infection|infestation|throat|lung|liver|kidney|nerve|"
    r"inflammation|pleura|organ(s)? of the body|body part|reproductive|"
    r"abnormal position|heraldry|test of reading|cook|flesh)\b|"
    r"\bprint(ed|ing)? in\b|\bcollector of\b|"
    r"\bgraphical record\b|\brecording instrument\b",
    re.I,
)

OFFENSIVE = re.compile(r"\b(offensive|derogatory|vulgar|slur|disparaging)\b", re.I)

PREFIXES = ("un", "in", "im", "il", "ir", "non", "dis", "mis", "re", "pre",
            "post", "over", "under", "anti", "semi", "sub", "super")

PARTICIPLE_GLOSS = re.compile(
    r"^(having|having been|covered with|filled with|consisting of|"
    r"of or relating to|resulting from)\b"
)

DOMAIN_PENALTY = {
    "noun.body": 0.45, "noun.food": 0.55, "noun.plant": 0.65, "noun.animal": 0.50,
    "noun.artifact": 0.20, "noun.substance": 0.35, "noun.phenomenon": 0.20,
    "noun.object": 0.15, "noun.quantity": 0.15, "noun.relation": 0.10,
    "adj.pert": 0.40, "adv.all": 0.35, "verb.body": 0.35, "verb.weather": 0.30,
    "verb.contact": 0.10, "verb.consumption": 0.20, "verb.competition": 0.15,
}

DOMAIN_BONUS = {
    "noun.cognition": 0.30, "noun.feeling": 0.35, "noun.attribute": 0.25,
    "noun.state": 0.20, "noun.communication": 0.20, "noun.act": 0.15,
    "noun.motive": 0.30, "noun.person": 0.10, "adj.all": 0.25,
    "verb.emotion": 0.25, "verb.cognition": 0.20, "verb.communication": 0.15,
}

# Fields that are almost never worth a vocabulary slot. Everything else is
# allowed and merely penalised, so gems like "defenestrate" (verb.contact),
# "zephyr" (noun.phenomenon), or "peripatetic" (adj.pert) survive.
# Domains that are fine for an occasional gem but mostly produce concrete
# clutter. They must at least appear once in the literary corpus.
CONCRETE_FIELDS = {
    "noun.artifact", "noun.object", "noun.location", "noun.shape",
    "noun.quantity", "noun.process", "noun.possession", "noun.time",
}

CORE_FIELDS = {
    "adj.all", "noun.feeling", "noun.cognition", "noun.attribute",
    "noun.state", "noun.communication", "noun.act", "noun.motive",
    "noun.relation", "verb.emotion", "verb.cognition", "verb.communication",
    "verb.social", "verb.stative", "verb.change",
}

BANNED_FIELDS = {
    "noun.body", "noun.food", "noun.plant", "noun.animal", "noun.substance",
    "verb.body", "verb.weather", "noun.Tops",
}

AGENTIVE_GLOSS = re.compile(
    r"^(a|an) \w+ who |^(a|an) .*?(worker|person|man|woman) (who|in|of)|"
    r"^someone who|^one who|"
    r"^(a|an) .*(person|man|woman|people)$|^the (student|person|man|woman) "
)
AGENTIVE_SUFFIX = re.compile(r"(er|or|ist)$")

ALPHA = re.compile(r"^[a-z]{4,18}$")
NUMERAL = re.compile(r"^[ivxlcdm]+$")
WORD_GLOSS = re.compile(r"^[a-z]")

# Limits for the general-frequency band. wordfreq zipf: 7=the, 4=common,
# 3=ordinary, 2=uncommon, 1=rare, 0=absent from the corpus.
ZIPF_MIN = 0.0
ZIPF_MAX = 3.42


@dataclass(slots=True)
class Candidate:
    word: str
    pos: str
    synset: Synset
    zipf: float = 0.0
    hits: int = 0
    per_million: float = 0.0
    gloss_q: float = 0.0
    complexity: float = 0.0
    sense_rich: float = 0.0
    domain: float = 0.0
    deriv: float = 0.0
    jargon: float = 0.0
    score: float = 0.0
    breadth: float = 0.0
    poetry: float = 0.0
    flags: list[str] = field(default_factory=list)


def inflections(word: str, pos: str, exceptions: dict[str, str]) -> set[str]:
    forms = {word}
    for surface, lemma in exceptions.items():
        if lemma == word:
            forms.add(surface)
    if pos in ("n", "v"):
        forms.add(word + "s")
        if word.endswith(("s", "x", "z", "ch", "sh")):
            forms.add(word + "es")
        if len(word) > 2 and word.endswith("y") and word[-2] not in VOWELS:
            forms.add(word[:-1] + "ies")
        if pos == "n" and word.endswith("f"):
            forms.add(word[:-1] + "ves")
    if pos == "v":
        if word.endswith("e"):
            forms.update({word + "d", word[:-1] + "ing"})
        else:
            forms.add(word + "ed")
            if (len(word) > 2 and word[-1] not in "aeiouwxy"
                    and word[-2] in "aeiou" and word[-3] not in "aeiou"):
                forms.update({word + word[-1] + "ed", word + word[-1] + "ing"})
            else:
                forms.add(word + "ing")
        if len(word) > 2 and word.endswith("y") and word[-2] not in VOWELS:
            forms.add(word[:-1] + "ied")
    if pos == "a":
        if word.endswith("e"):
            forms.update({word + "r", word + "st"})
        elif word.endswith("y"):
            forms.update({word[:-1] + "ier", word[:-1] + "iest"})
        else:
            forms.update({word + "er", word + "est"})
    return {f for f in forms if f}


def syllables(word: str) -> int:
    groups = re.findall(r"[aeiouy]+", word)
    count = len(groups)
    if word.endswith("e") and not word.endswith(("le", "ee", "ye")) and count > 1:
        count -= 1
    return max(1, count)


def gloss_quality(defn: str) -> tuple[float, list[str]]:
    words = defn.split()
    score = 0.5
    flags: list[str] = []
    if 4 <= len(words) <= 18:
        score += 0.25
    elif len(words) < 4:
        score -= 0.25
        flags.append("terse")
    else:
        score -= 0.15
        flags.append("verbose")
    if re.search(r"\b(obsolete|archaic|rare)\b", defn):
        score += 0.05
        flags.append("marked-rare")
    if re.search(r"\b(informal|colloquial|slang)\b", defn):
        score -= 0.15
        flags.append("informal")
    return max(0.0, min(1.0, score)), flags


ALLOWED_PAREN = re.compile(r"^\((archaic|obsolete|poetic|literary|rare|nonstandard)", re.I)
LEADING_PAREN = re.compile(r"^\([^)]{2,40}\)")


def jargon_score(defn: str) -> tuple[float, bool]:
    """Return (penalty 0..1, hard_reject)."""
    if HARD_JARGON.search(defn) or HARD_TERMS.search(defn):
        return 1.0, True
    if LEADING_PAREN.match(defn) and not ALLOWED_PAREN.match(defn):
        return 1.0, True
    hits = 0
    hard = False
    for pat in JARGON_PATTERNS:
        if re.search(pat, defn, re.I):
            hits += 1
            if pat.startswith(r"\b(a|an) (city") or "mythology" in pat:
                hard = True
    if re.search(r"\d", defn):
        hard = True
    if not WORD_GLOSS.match(defn):
        hits += 1
    return min(1.0, 0.45 * hits), hard or hits >= 2


def derivation_penalty(defn: str, word: str) -> float:
    lowered = defn.lower()
    penalty = 0.0
    for pat in DERIVATION_GLOSS:
        if re.search(pat, lowered):
            penalty = max(penalty, 0.5)
    if PARTICIPLE_GLOSS.match(lowered):
        penalty = max(penalty, 0.5)
    if word.endswith("ness"):
        penalty = max(penalty, 0.55)
    if word.endswith("ly") and lowered.startswith("in a"):
        penalty = max(penalty, 0.55)
    return penalty


def spelling_key(word: str) -> str:
    """Collapse British/American spelling variants so we keep one."""
    if len(word) < 6:
        return word
    for suffix, repl in (("isation", "ization"), ("our", "or"), ("ise", "ize"),
                         ("tre", "ter"), ("bre", "ber"), ("ae", "e"), ("oe", "e")):
        if word.endswith(suffix):
            return word[: -len(suffix)] + repl
    return word


def family_key(word: str) -> str:
    for suffix in ("lessness", "fulness", "ness", "lessly", "ly", "ity",
                   "ation", "tion", "ment", "ence", "ance", "able", "ible",
                   "ous", "ive", "al", "ic"):
        if word.endswith(suffix) and len(word) - len(suffix) >= 5:
            return word[: -len(suffix)]
    return word


def prefix_penalty(word: str, lemma_set: set[str], zipf_of: dict[str, float]) -> float:
    """Penalise transparent negatives/privatives: unorthodox, mispronounce."""
    for prefix in PREFIXES:
        if not word.startswith(prefix) or len(word) - len(prefix) < 4:
            continue
        base = word[len(prefix):]
        if base in lemma_set and zipf_of.get(base, 0.0) >= 2.6:
            return 0.32
    return 0.0


def is_compound(word: str, zipf_of: dict[str, float]) -> bool:
    """Reject obvious two-word compounds (windowpane, beefsteak, plowman)."""
    for cut in range(4, len(word) - 3):
        left, right = word[:cut], word[cut:]
        if zipf_of.get(left, 0.0) >= 4.3 and zipf_of.get(right, 0.0) >= 4.3:
            return True
    return False


def looks_inflected(word: str, exceptions: dict[str, str]) -> bool:
    if word in exceptions:
        return True
    return False


PROPER_IN_GLOSS = re.compile(r"[A-Z][a-z]{2,}")


def has_proper_name(definition: str) -> bool:
    """True if a capitalised name appears after the first word."""
    words = definition.split()
    return any(PROPER_IN_GLOSS.fullmatch(w.strip("(),.;:")) for w in words[1:])


def pick_synset(lemma: Lemma) -> Synset | None:
    if not lemma.synsets:
        return None
    best, best_q = None, -1.0
    for rank, synset in enumerate(lemma.synsets[:3]):
        if synset.instance:
            continue
        q, _ = gloss_quality(synset.definition)
        q += 0.60 * (2 - rank)
        if q > best_q:
            best, best_q = synset, q
    return best


def build_candidates(
    by_pos: dict[str, list[Lemma]],
    counts,
    total_tokens: int,
    zipf_of: dict[str, float],
    exceptions: dict[str, str],
    skip_words: set[str],
    lemma_set: set[str] | None = None,
    verb_set: set[str] | None = None,
) -> tuple[list[Candidate], dict[str, int]]:
    stats = {"lemmas": 0, "multiword": 0, "proper_noun": 0, "non_alpha": 0,
             "numeral": 0, "no_synset": 0, "jargon": 0, "too_common": 0,
             "too_rare": 0, "skipped": 0, "derivation": 0, "inflected": 0,
             "domain": 0, "compound": 0, "unattested": 0}
    candidates: list[Candidate] = []
    log_max = math.log10(1.0 + 40.0)
    lemma_set = lemma_set or set()
    verb_set = verb_set or set()

    for pos, lemmas in by_pos.items():
        for lemma in lemmas:
            stats["lemmas"] += 1
            word = lemma.word
            if " " in word or "_" in word:
                stats["multiword"] += 1
                continue
            if not ALPHA.match(word):
                stats["proper_noun"] += 1 if word[:1].isupper() else 0
                stats["non_alpha"] += 1 if not word[:1].isupper() else 0
                continue
            if NUMERAL.fullmatch(word) and len(word) > 1:
                stats["numeral"] += 1
                continue
            if word in skip_words:
                stats["skipped"] += 1
                continue
            if looks_inflected(word, exceptions):
                stats["inflected"] += 1
                continue
            if pos == "r" and word.endswith("ly"):
                stats["derivation"] += 1
                continue
            if word.endswith(("ised", "ized")):
                stats["derivation"] += 1
                continue
            if word.endswith("ing") and (word in verb_set or word[:-3] in verb_set
                                         or word[:-3] + "e" in verb_set):
                stats["derivation"] += 1
                continue
            if word.endswith("ed") and (word in verb_set or word[:-1] in verb_set
                                        or word[:-2] in lemma_set):
                stats["derivation"] += 1
                continue

            synset = pick_synset(lemma)
            if synset is None:
                stats["no_synset"] += 1
                continue

            if synset.lexname in BANNED_FIELDS:
                stats["domain"] += 1
                continue
            definition = synset.definition
            if pos in ("n", "v") and has_proper_name(definition):
                stats["proper_noun"] += 1
                continue
            if OFFENSIVE.search(definition):
                stats["jargon"] += 1
                continue
            if AGENTIVE_GLOSS.search(definition.lower()) and AGENTIVE_SUFFIX.search(word):
                stats["derivation"] += 1
                continue
            if is_compound(word, zipf_of):
                stats["compound"] += 1
                continue
            jargon, hard = jargon_score(definition)
            if hard:
                stats["jargon"] += 1
                continue

            derivation = derivation_penalty(definition, word)
            derivation = max(derivation, prefix_penalty(word, lemma_set, zipf_of))
            if derivation >= 0.5:
                stats["derivation"] += 1
                continue

            zipf = zipf_of.get(word, 0.0)
            if zipf >= ZIPF_MAX:
                stats["too_common"] += 1
                continue
            if zipf < ZIPF_MIN:
                stats["too_rare"] += 1
                continue

            hits = sum(counts.get(form, 0) for form in inflections(word, pos, exceptions))
            per_million = (hits / total_tokens) * 1_000_000 if total_tokens else 0.0
            if synset.lexname in CONCRETE_FIELDS and hits == 0:
                stats["unattested"] += 1
                continue

            gq, gflags = gloss_quality(definition)
            syl = syllables(word)
            length_fit = 1.0 - min(1.0, abs(len(word) - 9.0) / 7.0)
            syl_fit = 1.0 - min(1.0, abs(syl - 3.2) / 2.8)
            complexity = 0.55 * length_fit + 0.45 * syl_fit
            sense_rich = min(1.0, len(lemma.synsets) / 4.0)

            lit = min(1.0, math.log10(1.0 + per_million) / log_max)
            zipf_fit = 1.0 - min(1.0, abs(zipf - 2.35) / 1.9)
            common_pen = max(0.0, min(1.0, (zipf - 2.95) / 0.25))
            obscure_pen = max(0.0, min(1.0, (1.7 - zipf) / 1.7)) * (0.45 if hits else 1.0)

            cand = Candidate(
                word=word, pos=pos, synset=synset, zipf=zipf, hits=hits,
                per_million=per_million, gloss_q=gq, complexity=complexity,
                sense_rich=sense_rich,
                domain=DOMAIN_PENALTY.get(synset.lexname, 0.0) - DOMAIN_BONUS.get(synset.lexname, 0.0),
                deriv=derivation, jargon=jargon,
            )
            cand.flags = gflags
            cand.score = (
                0.26 * lit
                + 0.30 * zipf_fit
                + 0.18 * gq
                + 0.08 * complexity
                + 0.08 * sense_rich
                + 0.10 * (1.0 if hits else 0.0)
                - 0.45 * cand.domain
                - cand.deriv
                - cand.jargon
                - 0.9 * common_pen
                - 0.35 * obscure_pen
            )
            candidates.append(cand)
    return candidates, stats


def rescore(cands: list[Candidate], breadth_of: dict[str, int],
            n_books: int, poetry_of: dict[str, int] | None = None,
            n_poetry: int = 1) -> None:
    """Second pass: rank for *distinctiveness*, not for frequency.

    The pool is a vocabulary expander, so rarity is a feature until it turns
    into unattested obscurity. Breadth across books and poetry keeps it real.
    """
    denom = max(1, n_books)
    poetry_of = poetry_of or {}
    for cand in cands:
        breadth = breadth_of.get(cand.word, 0) / denom
        cand.breadth = breadth
        cand.poetry = poetry_of.get(cand.word, 0) / max(1, n_poetry)
        literary = 1.0 if re.search(r"\b(archaic|poetic|literary|rhetorical)\b", cand.synset.definition.lower()) else 0.0

        if cand.zipf <= 0.0:
            zipf_fit = 0.35  # absent from wordfreq, but still a real WordNet word
        else:
            zipf_fit = max(0.0, min(1.0, 1.0 - abs(cand.zipf - 2.10) / 1.90))
        hit_strength = min(1.0, math.log10(1.0 + cand.per_million) / math.log10(1.0 + 40.0))
        lit = 0.35 * hit_strength + 0.65 * breadth
        common_pen = max(0.0, min(1.0, (cand.zipf - 3.05) / 0.35))
        obscure_pen = max(0.0, min(1.0, (0.95 - cand.zipf) / 0.95)) * (0.0 if cand.hits else 1.0)
        if cand.word.endswith("ness"):
            obscure_pen += 0.18

        cand.score = (
            0.29 * zipf_fit
            + 0.20 * lit
            + 0.16 * cand.poetry
            + 0.13 * cand.gloss_q
            + 0.10 * cand.complexity
            + 0.05 * cand.sense_rich
            + 0.05 * literary
            - 0.40 * cand.domain
            - cand.deriv
            - cand.jargon
            - 0.90 * common_pen
            - 0.30 * obscure_pen
        )
