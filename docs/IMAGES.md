# Images with a question in the terminal

PR 5 of the terminal plan approved on 2026-11-27. The roadmap of 2026-12-01 parked it, and it was built on 2026-12-11, on top of `@file` mentions ([`MENTIONS.md`](MENTIONS.md)). It covers the terminal only; VS Code already reads images its own way and is unchanged.

## What the user sees

```text
  [image 1: error.png · 240 KB]
  backspace on an empty prompt removes the last
➤ what's wrong in this screenshot
```

After sending:

```text
you: [image 1: error.png] what's wrong in this screenshot
↳ image error.png · 1568×882 · 212 KB attached
```

There are three ways to attach a picture, each using only what the system already has:

1. **Drag it onto the terminal, or paste its path.** A paste that is exactly one existing picture's path becomes a chip. Every way a terminal writes a dragged file is taken:
   - plain, `'quoted'` or `"quoted"`;
   - with `\ ` escaped spaces;
   - as a `file://` URL;
   - as a Windows path.

   Two paths, a sentence, a missing file or a file without a picture's name are pasted as text, as before.
2. **`@shot.png`** names a picture of the project like any other file. The daemon sees from its first bytes that it is a picture, and sends it as one rather than refusing it as "not text".
3. **ctrl+v with a picture on the clipboard.** The paste works the same as before; ctrl+v also asks the system whether the clipboard holds a picture:
   - macOS uses `osascript`;
   - Windows uses PowerShell;
   - Linux uses `wl-paste` or `xclip`, only when one is installed.

   With neither, ctrl+v stays quiet, per the owner's rule of 2026-10-25: no note, and no new clipboard programs. The picture is written to `<user cache>/mochiii/clipboard/` (folder 0700, file 0600, removed after a day), never to a shared `/tmp` name.

How the chips behave:
- A question takes at most **4 pictures**.
- **Backspace on an empty prompt** removes the last chip.
- A **command** (`/help`, `/team …`) leaves the chips for the next question.
- **The first picture in a run** shows one line: images go to the provider as they are, and the secret scrubber reads text, not pictures.

## The rules

1. **The client sends paths; the daemon reads pictures.** Each chip goes to the daemon as `protocol.AttachedOutput{Kind: "image", Path}` (`protocol/images.go`). The daemon (`daemon/images.go`) checks the picture, scales it and encodes it again, then says what it did with each one. The line under the question comes from that report and nothing else.
2. **Where a picture may come from.**
   - A project path is read through `editapply.ResolveSafeTargetPath`, the same gate as `read_file`, so `.git`, `.mochiii`, secret-named files and links that lead out are refused.
   - A path outside the project is read because the user named it. Credential locations are the exception (`outsideReadRefusal`: `~/.ssh`, `/proc`, Mochiii's own state, …). They are judged both as written and where a link leads.
3. **Checked before anything is decoded:**
   - at most 20 MB on disk;
   - the first bytes must say PNG, JPEG or GIF. WebP is refused by name, because decoding it would need a new dependency;
   - the dimensions are read from the header alone (`image.DecodeConfig`): over 50 megapixels is refused, so a small file claiming to be enormous never reaches the decoder.
4. **Scaled and re-encoded.**
   - Scaling is to at most 1568 px on the long side, by an area-averaging scaler of about 30 lines (`shrinkImage`), with no dependency.
   - PNG stays PNG, JPEG stays JPEG at quality 85, and GIF becomes a PNG of its first frame.
   - A PNG that would still be over 4 MB (a photograph saved as PNG) is sent as a JPEG instead, because some providers refuse a picture over 5 MB. Screenshots compress far below that and stay sharp.
   - Re-encoding drops EXIF, GPS and every other chunk the file carried.
5. **One request shape for every provider.** `chatMessage` gains `Images`, which is never serialised as a field. Its `MarshalJSON` writes the OpenAI-style content array (a text part, then `image_url` parts with data URLs) only when there are images. Every request without one is byte-for-byte what it was, and a test pins that.
6. **The question carries them, once.**
   - The pictures join the last user message, which is the question (`server.go`'s `messages :=` line, in place).
   - The text keeps `[image 1: error.png]`, which is what is shown, sent and stored.
   - The picture itself is never stored, and a later question does not send it again.
7. **Sizing.** The size fit (`messageBytes`) and a local model's output cap (`fitOutputCap`) count a picture at its estimated token cost, width × height / 750. They never count its base64.
8. **A model that can't see.**
   - Whether a model takes images is not known until a picture is sent.
   - A refusal (400/404/415/422) that mentions images, vision or modality is remembered for that endpoint and model. A refusal about a picture's size ("image exceeds 5 MB") is not: that model can see. The turn ends with "this model can't see images — choose one that can with /model, or ask without the image".
   - From then on, a question with a picture to that model stops before anything is sent or billed.
   - The picture is never dropped to answer anyway: an answer about an image the model never saw is worse than no answer.
9. **Not taken:**
   - a `/team` run and a long task refuse their pictures with the reason;
   - headless runs don't attach pictures.
   - A daemon too old for images is not sent them, and the line says so.

## Cost

A 1568 × 882 picture is about 1,850 tokens on each call. An agent turn sends the question again on every call, so the picture goes again too. `/usage` shows what it really cost, and the day's spending limit holds as always.

## Privacy

Pictures go to the model provider as they are. The key scrubber reads text; it can't read a key in a screenshot. The first picture in a run says so, and [`SECURITY_MODEL.md`](../SECURITY_MODEL.md) records it.

## Tests

- `daemon/images_test.go`:
  - the format comes from the first bytes, and a text file named `.png` is refused;
  - the megapixel bound applies before decoding;
  - scaling works, and EXIF and PNG text chunks are dropped;
  - GIF goes as PNG, and the scaler averages;
  - a request without an image is byte-for-byte unchanged, and one with an image has the content-array shape;
  - the size fit counts images by tokens;
  - a model that can't see is learned once;
  - the refusals match `read_file`'s, including a link into `~/.ssh`;
  - the bounds hold, and `/team` and long tasks refuse.
- `clients/tui/images_test.go`:
  - the matrix of dragged-path shapes;
  - a paste becomes a chip, and the privacy line is said once;
  - the bound and backspace;
  - the question carries its pictures and labels;
  - a command keeps the chips;
  - an older daemon is told about, and not sent anything;
  - the report line;
  - ctrl+v with no clipboard program does nothing, and with one gives a private file and a chip.

## Not in this PR

- VS Code.
- Headless runs.
- OCR for text-only models.
- WebP.
- Pictures in `/team` and long tasks.
- Converting an image path typed (not pasted) into the middle of a question.

## A picture for a model that cannot see: its text, by OCR (2026-12-12)

**Before:** a question with a picture, put to a text-only model, stopped with "this model can't see images". Most local models are text-only.

**Now:** the model gets the text in the picture instead, read on this machine. The person is told, in the transcript:

> this model can't see pictures, so the text in trace.png was read on this machine (OCR) and sent instead: layout, colours and anything that isn't text never reached it

**When it happens.** Only for a model known to take no images:
- a provider refused a picture for it, and the refusal named images (`refusesImages`). The question is then sent again at once, with the text, so the person never sees the refusal;
- or Ollama's `/api/show` lists the model's capabilities without `vision`. This is read when the terminal checks a local model.

A model that can see always gets the picture itself.

**What the model reads.** The question as typed, then for each picture:

```
[trace.png: a picture the model cannot see. Its text, read by OCR -- the layout, colours and anything that is not text are lost, and a character may be misread:]
panic: runtime error: index out of range [3] with length 3
...
[end of the text read from trace.png]
```

- The text goes through the same secret scrubber as a typed question, because a screenshot of a terminal holds keys as often as a paste does.
- A line in the picture that copies the end marker is changed, so the picture cannot close its own block.
- A picture with no text says so in one line.
- Nothing of it is stored. The stored question is what was typed, as for any picture.

**How it runs.**
- `mochiii __ocr` is a role of the same binary. It runs as one process per picture: the daemon writes the picture to it and reads JSON back. The code is in `helper/ocrrole.go` and `helper/ocr.go`.
- Bounds:
  - 90 s per picture;
  - 1 MB of output;
  - one picture at a time;
  - up to 400 text boxes and 32 KB of text per picture.
- The same picture's text is remembered (16 pictures), so an agent turn, which sends its question on every call, reads it once.
- Measured on this laptop: 0.6 s and 108 MB at peak for a small picture; 3.9 s and 387 MB for a full 1568×1000 screen of code. Detection at that size is most of it, and the memory is gone when the process ends.

**The models.** PaddleOCR's (Apache-2.0), as ONNX, from `monkt/paddleocr-onnx` at revision `7b02d0a3…`, pinned by size and sha256 in `daemon/ocr.go`:

| file | what | size |
|---|---|---|
| `det.onnx` | PP-OCRv3 mobile text detection | 2.4 MB |
| `rec.onnx` | PP-OCRv5 English mobile recognition | 7.8 MB |
| `dict.txt` | its 436 characters | 1.4 KB |

- They are downloaded on first use to `~/.mochiii/models/paddleocr-en-v3det-v5rec/`, together with ONNX Runtime if code search never fetched it.
- They run through the ONNX Runtime code search already uses. `ort.Session.RunFloat` is new; it is the float32-input counterpart of `Run`.
- The 88 MB server detector was not taken. The mobile one read every test line exactly.

**If OCR cannot run**, the question stops exactly as before, with the same line. That happens with:
- the static musl build, which has no ONNX Runtime;
- Intel Macs, which have none;
- a failed download.

**What it does not do:**
- Text at a slant is read as its upright box.
- Handwriting and non-Latin scripts are outside the English recogniser.
- Diagrams, charts and photographs give only whatever words they hold.

### Tests

- **Daemon (`daemon/ocr_test.go`)** (OCR is a stand-in in every daemon test, so none downloads anything):
  - a refusal is answered with the text, the picture is never sent again, it is read once, and the person is told;
  - without OCR, the question stops as before;
  - a model that sees gets the picture;
  - the text is scrubbed and fenced;
  - names are one clean line, with no `@`;
  - one notice per turn;
  - an Ollama model without `vision` is known blind before anything is sent.
  - the models are pinned to a revision by its full hash, with a size and a sha256 for each.
- **Helper (`helper/ocr_test.go`):**
  - a committed screenshot of a Go panic (`testdata/ocr_trace.png`) reads back line for line, using the real models, which are skipped when not cached;
  - CTC decoding;
  - detection sizes;
  - boxes from a probability map;
  - reading order;
  - unsure boxes are dropped;
  - the role refuses bad input before loading anything.
- **Removal checks** on a copy: 27 of 27 caught, each as a failing test and not as a build error. Four mutations first failed to compile, and one survived (dropping the "unsure line" filter, which the clean fixture never exercises); they were rewritten or given a test before counting.
- **pty drill** (`~/.cache/mochiii-harness/ocr-drill`), with the real terminal client, a stand-in provider that refuses pictures as text-only providers do, and a scratch HOME. It downloads the real models from their pinned revision. 5 of 5 checks passed:
  - the models were verified;
  - the picture was sent once and never again;
  - both questions reached the model with the text;
  - the text was framed as OCR;
  - nothing of it was stored.
- **Measured** on a 1568×1000 screenshot of 57 lines of 13-pixel code: all 57 lines found, in order, with 93% of characters right (most misses were `%` read as `s`).
