# sysfield-benchmark release publisher

This offline tool accepts only explicitly reviewed public JSON, validates its fields and metrics, writes an immutable release file, and atomically replaces `current.json` on the same filesystem. It never queries the competition database. Existing release identifiers cannot be overwritten.

```sh
node tools/benchmark-publisher/publish.mjs reviewed-public-release.json /path/to/static/benchmark-data
```

`completionRate` is a fraction in [0,1]; duration is seconds; cost is USD; tokens are nonnegative safe integers. The benchmark version defines the scoring rules. All metrics must be finite. The schema is a publication format, not a claim that scoring/export integration is implemented.

Before publication, review eligibility, benchmark version and privacy. The tool validates structure, not organizational approval. Serve `current.json` with revalidation; immutable `releases/*.json` may be cached. Retain previous releases and republish an independently reviewed pointer for rollback. No release is published automatically and the UI remains explicitly unpublished until a real data integration is approved.
