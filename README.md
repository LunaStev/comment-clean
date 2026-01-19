# Comments Clean

If a comment contains non-ASCII characters (0x80 or higher),
- remove them or
- replace them with English phrases (not "normalize" them to English).

---

## Usage:

**Build**

```bash
go build -o comment-clean .
```

**Apply to the current directory (recursively)**

- Remove non-English comments:

```bash
./comment-clean --mode remove --write
```

- Replace non-English comments with English text:

```bash
./comment-clean --mode replace --write
```

- Disable the change (dry run) and only display files that will be changed:

```bash
./comment-clean --mode replace
```