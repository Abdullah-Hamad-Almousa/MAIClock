# tzdata

Embedded searchable city/country to IANA time-zone catalog (`cities.tsv`) for the World tab, loaded lazily on demand by `internal/ui`.

Format: tab-separated UTF-8 lines of `City<TAB>Country<TAB>IANA_TZ`; blank lines and `#` comments are ignored.
IANA time-zone rules themselves are compiled into the binary via Go's standard library `time/tzdata` package (imported in `internal/model`) so every zone resolves consistently on Linux, Windows, and macOS.
