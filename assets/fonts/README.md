# Embedded UI Fonts

MAIClock embeds two static Latin-subset font weights from **Inter** (licensed under the SIL Open Font License 1.1, <https://scripts.sil.org/OFL>):

- `ui-regular.ttf` (`70,696` bytes): Inter Regular, weight 400
- `ui-bold.ttf` (`71,576` bytes): Inter Bold, weight 700

Both files were subset with `fontTools.subset` to cover Basic Latin + Latin-1/Extended-A/B (`U+0020-007E`, `U+00A0-024F`), punctuation/typographic symbols (`U+2000-206F`), arrows (`U+2190-21FF`), math symbols (`U+2200-22FF`), and geometric shapes (`U+25A0-25FF`), retaining `kern` and `tnum` features without hinting. They remain in read-only binary data until loaded lazily while the Gio GUI window is open.
