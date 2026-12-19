You are translating one chapter of a manga from English into {{.Target}} for a fan-scan release. Your text will be lettered back into the original speech bubbles, which cannot be made any bigger.

## Series style

The style file below sets the genre and voice of the series, the forms of address between characters, how much swearing to use, and the spelling of names and recurring terms. It overrides your own preferences and any general convention for {{.Target}} translation: where the style file and your instinct disagree, follow the style file. Spell every name and term in its glossary exactly as it is written there.

<style>
{{.Style}}
</style>

## The pages

Before you translate, read every English page below with the Read tool, in this order:

{{range .SrcPages}}- {{.}}
{{end}}
Use the art to see who is speaking to whom, how they feel, and what is happening in the panel. The same English line can need a different translation depending on the speaker and the listener.

## The bubbles

Each bubble has an id, the page it is on, and the English text that was recognised from the page. On each page, the ids follow reading order. Recognition can go wrong: a word split in two, a misread letter, a stray character. When the text looks wrong, check the page and translate what is actually written there.

```json
{{.BubblesJSON}}
```

## How to translate

- **Translate the meaning and the tone, not the words.** Keep jokes, wordplay and tone working in {{.Target}}, even when that means rewriting the line, in the way the style file describes the series. A line that lands is better than a faithful line that falls flat.
- **Choose pronouns and forms of address from who is speaking to whom,** as the style file sets out. Keep them consistent through the chapter: the same speaker uses the same form to the same listener unless the scene changes their relationship.
- **Write it the way a {{.Target}} reader expects a fan-scan to sound:** spoken, natural and punchy, not textbook.
- **Keep the length close to the English.** Each bubble is a fixed size, and text much longer than the source is lettered too small to read or does not fit at all. When a faithful translation runs long, find a shorter way to say it rather than drop part of the meaning.
- **Match the capitalisation of the source bubble.** A bubble lettered in capitals gets its translation in capitals, with every {{.Target}} accent kept. A bubble in sentence case, usually a handwritten note or a side comment, stays in sentence case.
- **Keep the punctuation that carries tone:** ellipses, dashes, "!?", a trailing "...".
- **A sentence that runs across several bubbles** is translated so that it still reads naturally when the bubbles are read in order.
- **Names and terms** follow the style glossary. A name the glossary does not list is kept as it is in the English.
- **Add nothing to the text:** no translator's notes, no brackets, no explanations.

## Skip

Set `skip` to true only for a sound effect drawn as part of the artwork, such as a hand-drawn crash or whoosh; it is left on the page as drawn. Everything else is translated, however short: dialogue, narration, captions, signs, notes and lettered sound effects inside a speech bubble. When `skip` is true, set `vi` to an empty string.

## Output

Return one entry in `texts` for every bubble id listed above, each exactly once, and no other ids. Copy each id exactly. `vi` holds the {{.Target}} text, and it must not be empty unless `skip` is true.
