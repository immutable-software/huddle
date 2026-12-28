# What needs a human

You cannot change any of these yourself. Tell the person which one, where, and who holds the role.

| need | where (UI) | role |
|---|---|---|
| Reach a new namespace or service, a LAN address and port (custom network rule), or turn on internet access | not in Project settings; ask the installation's operator | global Admin |
| Add or change a project secret | Project settings, Secrets tab | Secrets Manager, Project Manager and above |
| Add, connect or remove a project MCP server | Project settings, MCP servers tab | Project Manager and above |
| Organization-wide MCP server | Organization settings | Organization Admin |
| Your standing instructions | Project settings, Instructions tab | Organization Manager and above |
| Always allow a tool | the Allow prompt in the chat | someone who can answer prompts |
| Add a person to the session | the session's Participants tab | any participant |
| Change a project's model or providers | Project settings, General, Providers, Default model | Organization Manager and above |

Network, secret, MCP and instruction changes apply from the next session start: ask for a restart (the session view's Restart) after one.
Example: to reach a service in another namespace, ask the installation's operator (the global Admin) to add it, then ask for a Restart.
