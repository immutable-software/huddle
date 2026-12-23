# GitHub access

- Linked repositories are cloned under `/repos/<name>` (session.md lists them). Each clone holds its own GitHub installation token in a repo-local git credential helper, so plain `git fetch` and `git push` there work. `gh` takes the token of the repository it targets from the same place.
- A token lasts one hour. The harness refreshes them for you: about 10 minutes before the earliest expires, and at once after a git or `gh` call fails on authentication (a 401). You do not need to restart. `GH_TOKEN` in a new shell command is set from the default clone's current token.
- Do not set `GIT_CONFIG_*` extraheaders or store a token yourself: a fixed header would override the refreshed credential.
- A refresh is answered at most once a minute per session. If one fails (GitHub down, an installation suspended) the old credential stays until it expires and the harness retries. A repository unlinked since the launch loses its token at the next refresh.
- You cannot link or unlink a repository; a Project Manager does that in Project settings. Never print a token.
