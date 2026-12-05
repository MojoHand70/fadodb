# Pictures kept for the tests

The tests draw their pictures in code (`image_test.go`), but for two:
a lossy WebP cannot be drawn without an encoder, which the engine does
not carry. These two come unchanged from the tests of
`golang.org/x/image` v0.48.0 (`testdata/`), copyright The Go Authors,
under the BSD-3-Clause licence of that module, as
[THIRD_PARTY_NOTICES.md](../../../THIRD_PARTY_NOTICES.md) gives it:

- `blue-purple-pink.lossy.webp`: 150 by 100, lossy (VP8).
- `yellow_rose.lossy-with-alpha.webp`: 400 by 301, lossy with an alpha
  channel (VP8X with ALPH).
