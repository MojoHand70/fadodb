# ADR-0113: Pictures: the schema `Image`, measured and made small by the server

- Status: Proposed; built by #339; a WebP's small copy by the owner's word of 2026-12-05, built by the next pull request. Amends ADR-0031 (a tenth schema the engine brings, `Image`), ADR-0033 (a picture put is measured and a small copy of it is kept as a further blob, where that record left thumbnails to the embedder), ADR-0112 (a free table's column may hold an `Image` or rows of them, beside a `File`)
- Date: 2026-12-05

## Context

On 2026-12-04 the owner asked for the Repeater, a component of the
face that draws one row of parts for each row of a query, "as a main
component for an eShop": a table or a class of products, and the
Repeater showing a query of them, active ones only. He wrote: "One
thing that we miss for repeater I think is an 'image type' of data.
... The problem I see are multiple product images. We should not just
patch this. We should be structurally ready for that." Asked whether
pictures should be a shape of their own in the engine, with the server
making the small copy, he answered "1. yes" on 2026-12-05.

What stands today, tried on the engine of 2026-12-03 (280881c):

- A picture is a file. A variable `{"type": "object", "schema":
  "File"}` holds its hash, name, media type and size, and `rows` of
  `File` hold several. A query lists both: `QUERY(Product, {name,
  price, cover, images}, STATE() = "active", {name})` gave Ann each
  product with its three pictures.
- Nothing says that a file is a picture but its media type, and that
  is the caller's word. A PDF goes into a gallery as easily as a
  photo.
- The engine does not know how wide or tall a picture is, so a page
  cannot keep room for it, and the page moves while pictures load.
- There is no small copy. ADR-0033 left "thumbnails, previews and
  extracted text" to the embedder. A page of forty products loads
  forty photos as the phone took them, a few megabytes each.
- No word says what a picture shows, for a person who cannot see it
  and for a search engine.

The case. The shop **Acme Home** sells mugs, lamps and notebooks. Ola
is a designer. Jan works in the shop and photographs the goods with
his phone. Ann buys. An agent, "Copywriter", writes the words of the
shop for Jan.

1. Ola makes the class `Product` with `images`, rows of `Image`.
2. Jan adds the mug and puts three photos from his phone, 4032 by 3024
   pixels and about 3 MB each. He never types a size.
3. Ann opens the shop on her phone. Each tile loads a copy of about
   60 KB, and the page keeps the right room for it before it arrives.
   She opens the mug and sees the three photos whole.
4. Jan tries to put the shop's price list, a PDF, among the pictures,
   and is refused.
5. Copywriter is asked to describe the photos. It reads the small
   copies and writes what each one shows, as Jan, and Jan's rights
   apply.

## Decision

1. **A tenth schema the engine brings: `Image`.** Its name is taken
   in every database, as `File`'s is (ADR-0031).

   | Field | Type | What it is |
   |---|---|---|
   | `file` | `object<File>` | the picture as it was put |
   | `small` | `object<File>` | the small copy the server made, or blank (item 5) |
   | `width` | `int` | the width of the picture as it is seen, in pixels |
   | `height` | `int` | its height as it is seen, in pixels |
   | `alt` | `text` | what the picture shows, in words, for a person who cannot see it |

   A picture is a `File` inside, so everything the engine does with a
   file holds for both `file` and `small`: they are checked when they
   are set, served through the document that holds them, under its
   read rule and its rights, kept in its history, and sent by an action
   (ADR-0107).

2. **A class says it as it says any object.** One picture:

   ```json
   "photo": {"type": "object", "schema": "Image"}
   ```

   Several, in their order:

   ```json
   "images": {"type": "rows", "schema": "Image"}
   ```

   The order of the rows is the order of the pictures, and the first
   is the cover. A class that wants a cover of its own adds a variable
   for it. The whole class of the case:

   ```json
   {
     "name": "Product",
     "app": "Shop",
     "title": "name",
     "variables": {
       "name":   {"type": "text", "required": true, "label": "Name"},
       "price":  {"type": "money(2)", "label": "Price"},
       "images": {"type": "rows", "schema": "Image", "label": "Pictures"}
     },
     "states": {"initial": "draft", "list": ["draft", "active", "retired"]},
     "transitions": [
       {"name": "publish", "from": "draft", "to": "active", "label": "Put on sale"},
       {"name": "retire", "from": "active", "to": "retired", "label": "Take off sale"}
     ],
     "access": {
       "read":   "STATE() = \"active\" OR INGROUP(\"shop\")",
       "create": "INGROUP(\"shop\")",
       "update": "INGROUP(\"shop\")",
       "delete": "FALSE"
     }
   }
   ```

   Whether `images[1]` reads as written was the formula language's to
   confirm when this was built. It does not: the language has no index
   of a row, and a formula's value is never a whole object. So `cover`
   is left out of the case, and a page takes the first row. A formula
   reads a field of the first picture with `INDEX(images.width, 1)`,
   and a field of one picture held alone with `photo.width`; a field
   two objects down in a row, `images.file.name`, is not reachable in a
   formula yet, as for any rows of objects.

3. **The server measures a picture when its bytes are put.** A put
   whose bytes are a PNG, a JPEG, a GIF or a WebP picture answers its
   width and height beside the facts of the file. The engine reads
   them from the bytes, never from the caller. A JPEG's orientation
   is applied, so a photo taken upright is measured upright. The
   measure is kept in the database beside the hash, whichever store
   holds the bytes. A put of any other file answers as today.

4. **An `Image` is checked when it is set.** Its `file` must be bytes
   the server measured as a picture. Otherwise the change is refused,
   `not_an_image`, naming the variable and the file's media type.
   `width`, `height` and `small` are the server's. A caller who leaves
   them out gets them filled from the measure in the same commit. A
   caller who gives them gets them checked, and a value that differs
   is refused, `bad_value`. So an agent sets `{"file": {…}, "alt":
   "…"}` and nothing else. The commit reads the kept measure and
   decodes nothing.

5. **The small copy.** When a picture is put, the server makes a copy
   whose longer side is 640 pixels and keeps it as a further blob in
   the same store. A picture with an opaque background becomes a JPEG
   of quality 82. A picture with transparency stays a PNG. Only the
   first frame of a moving GIF is kept. The copy carries no metadata
   from the original: no place where a photo was taken, no camera.
   The original is kept as it was put. `small` stays blank when:
   - the picture is no longer than 640 pixels on either side, so a
     page shows `file`;
   - the picture is a moving WebP, which the decoder draws no frame of.

   A WebP gets its copy as any picture does. The record first left it
   blank, since the standard library of Go reads a WebP's size but
   cannot draw one and the engine takes no new dependency unasked. The
   owner's word of 2026-12-05: "yes use the golang.org/x/image
   library". So the engine imports `golang.org/x/image/webp`, the WebP
   decoder of the Go team, BSD-3-Clause, and nothing else of that
   module.

   The copy is made in pure Go, with the standard library's PNG, JPEG
   and GIF decoders, the WebP decoder of `golang.org/x/image`, and a
   scaler of the engine's own that averages each block of pixels. Nothing of it runs under the writer's lock:
   it is done at the put, before any commit names the picture.

6. **Limits.** A picture over 40 million pixels is kept as a file but
   not measured, so it cannot be set as an `Image`. It is refused,
   `not_an_image`, with a hint that names the limit. Drawing such a
   picture would take more than 160 MB of memory. The limit is read
   from the bytes' header before anything is drawn. The bytes stay
   under the database's limit for a file, as every file does
   (ADR-0033).

7. **What a page and an agent read.** A document, a list and a query
   answer an `Image` as the object it is, with `file` and `small` as
   files. A page opens `small.hash` for a tile and `file.hash` for the
   whole picture, through the file route that serves any file a
   document holds. An agent's tool answers the same object.

8. **A `File` variable made an `Image`.** A class may change a variable
   from `File` to `Image`, or rows of `File` to rows of `Image`, as its
   next version. Every value it holds must be a picture the server
   measured. If one is not, the version is refused, `bad_value`, naming
   the first document. A picture put before this record has no measure,
   so the change measures it and makes its small copy once. The past
   versions of each document keep their `File` values as they were.

9. **A free table's column** (ADR-0112, item 9) may be `{"type":
   "object", "schema": "Image"}` or rows of `Image`, beside `File`. The
   checks of items 4 and 6 apply to a row as to a document.

10. **The words for a picture.** `alt` is text like any other, with
    the rights of its variable. The engine does not write it. A
    person, or an agent through a rule that asks a model (ADR-0107
    sends the small copy), does.

## Later

- More than one size: a list of copies, so that a page picks by the
  width it has.
- A point of interest, so that a square tile cuts a tall photo around
  the face and not the feet.
- A small copy of a moving WebP, and of a moving GIF beyond its first
  frame.
- HEIC, the format of an iPhone's own photos: it is kept as a file
  and refused as an `Image`, so a page converts it before the put.
- Videos.

## Consequences

- A page shows forty products with forty small copies, and keeps the
  room of each before it arrives. Studio's Repeater (Studio record
  0021) reads `small` for a tile and `file` for the whole picture, and
  a page of products no longer depends on how large the phone's photo
  was.
- A gallery holds only pictures.
- The server spends a moment of work on each picture put. A put of a
  12-megapixel photo takes longer, by the drawing of one copy.
- Each picture is kept twice: the original and its copy of about
  60 KB.
- The storage schema gains a table of the measures, one row per
  picture's hash. A database opened by an engine with this record
  gains the table, and an older engine ignores it.
- The browser's formula machine, the Go machine and SQL read an
  `Image`'s fields as they read any object's (ADR-0031). The
  conformance suite gains cases for `photo.width`, a field of the file
  inside a picture, and an `Image` in a condition.
- An app exported with its documents (ADR-0108) carries the small
  copies as further files. The importing database measures them again
  as they are put.
