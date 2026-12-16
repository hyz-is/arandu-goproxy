# Skills

Procedures an assistant follows when working on this package.

They live in `.agents/skills/<name>/SKILL.md`, which is the path the coding
assistants read from. Each file opens with frontmatter carrying a `name` and a
`description`; the `name` has to equal the directory name exactly, or the skill
is not loaded.

| skill | when it fires |
| --- | --- |
| `goproxy-release` | the gates, a dependency, a version, a tag |
