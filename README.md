# o-json-v3

A dual-host, zero-BubbleTea modal JSON & JSONL workspace built on [`ofam.dev/ochazuke-v3`](https://ofam.dev/ochazuke-v3) and [`ofam.dev/o-edit`](https://ofam.dev/o-edit).

- **Standalone TTY:** `o-json-v3 [file.json]` (or piped stdin / scratch buffer)
- **Wave 4 Bright Native Extension Page:** `o-json-v3 --bright-api [file.json]`
- **Structure-driven restructuring:** merged schema tree (`space` select, `r` rename, `x` drop, `p` project, `W` wrap/nest, `U` unwrap/hoist, `alt+j`/`alt+k` reorder keys, `F` flatten, `K`/`E` array↔object, `G` group, `T` cast/`fromjson`, `a` add field, `P` editable recipe, `D` before→after diff, `y j` copy `jq`)
- **Fast traversal & faceted filtering:** sticky breadcrumb, `@` fuzzy schema jumper, `f` faceted distinct-value picker with counts, removable filter pills, `ctrl+w h/l` + border-crossing `h/l`, and `g j` / `g k` in Table view to jump straight to the next/previous non-empty cell in the current column.

See [API.md](API.md) for the stripped-down agent-readable API reference.
