# Secrets

- Project secrets and organization secrets are delivered to you as environment variables, by name. An organization secret reaches every project of its organization; a project secret of the same name replaces it for that project. The names (project and inherited) are listed in Project settings, Secrets tab; the values are write-only there. No API route returns a value; only a session shell (a Shell User's, and so a Project Manager's and above) holds them in its environment.
- Use them by name (`$NAME`). Never print them, echo them into the chat, write them to files under `/workspace` (people and project tokens can read that folder), or put them in a URL. Huddle redacts known secret values from output, but do not rely on it.
- The `HUDDLE_` prefix is reserved. The model provider credential is in your environment too but is not one of your secrets: do not print it or send it anywhere.
- You cannot add or change a secret. An organization secret is set by an Organization Admin in Organization settings. A person with the Secrets Manager role (a Project Manager and above) sets it in Project settings, Secrets tab. It applies from the next session start.
