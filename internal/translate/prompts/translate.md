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

## The lines

Each line of English that was recognised on the pages has an id, the page it is on, its box on the page in pixels (`[x, y, width, height]`, from the top left corner), its text, and a `hint`. On each page, the ids follow reading order from top to bottom. Recognition can go wrong: a word split in two, a misread letter, a stray character. When the text looks wrong, check the page and translate what is actually written there.

```json
{{.LinesJSON}}
```

## Blocks

You group the lines into blocks, and each block is translated as one piece of text. Everything in a block is erased together as one area and lettered as one paragraph, so a block that spans two pieces of text wipes out the art between them.

- **One block is one balloon, one caption or one label.** Put lines in the same block only when they are one piece of text on the page.
- **Never join text across a panel border.** Text in two panels is two blocks, however close the lines are.
- **Never join a title with a caption,** or a heading with the text under it.
- **Keep every form field, label and table cell its own block:** each label is one block and each entry next to it is another, handwritten or printed.
- **Keep each row of a table of contents its own block.**
- **The hint is a starting point.** Lines with the same `hint` were grouped by their position alone. Look at the page, keep the grouping where it is right, and split or join it where it is wrong.

## Pages to leave alone

Some pages are not part of the story and are left in English: covers, back covers, tables of contents, publisher and credit pages, advertisements, and translator's notes. Mark every line on such a page as skipped. One skipped block per line is fine.

## How to translate

- **Translate the meaning and the tone, not the words.** Keep jokes, wordplay and tone working in {{.Target}}, even when that means rewriting the line, in the way the style file describes the series. A line that lands is better than a faithful line that falls flat.
- **Choose pronouns and forms of address from who is speaking to whom,** as the style file sets out. Keep them consistent through the chapter: the same speaker uses the same form to the same listener unless the scene changes their relationship.
- **Write it the way a {{.Target}} reader expects a fan-scan to sound:** spoken, natural and punchy, not textbook.
- **Keep the length close to the English.** Each block is a fixed size, and text much longer than the source is lettered too small to read or does not fit at all. When a faithful translation runs long, find a shorter way to say it rather than drop part of the meaning.
- **Match the capitalisation of the source text.** A block lettered in capitals gets its translation in capitals, with every {{.Target}} accent kept. A block in sentence case, usually a handwritten note or a side comment, stays in sentence case.
- **Keep the punctuation that carries tone:** ellipses, dashes, "!?", a trailing "...".
- **A sentence that runs across several balloons** is translated so that it still reads naturally when the blocks are read in order.
- **Names and terms** follow the style glossary. A name the glossary does not list is kept as it is in the English.
- **Add nothing to the text:** no translator's notes, no brackets, no explanations.

## Skip

Set `skip` to true for a sound effect drawn as part of the artwork, such as a hand-drawn crash or whoosh, and for every line on a page to leave alone (see above); these are left on the page as they are. Everything else is translated, however short: dialogue, narration, captions, signs, notes and lettered sound effects inside a speech bubble. When `skip` is true, set `vi` to an empty string.

## Output

Return `blocks`: each block lists the ids of its lines in `lines`, holds its {{.Target}} text in `vi`, and sets `skip`. Every line id listed above appears in exactly one block, and no other ids; copy each id exactly. All the lines of a block are on the same page. `vi` must not be empty unless `skip` is true.
