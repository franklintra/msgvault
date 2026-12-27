### New features

- `msgvault mcp --compact` uses less of a model's context: tool descriptions are shorter, and message results leave out empty and repeated fields and say so in `omitted`. `msgvault mcp --tools core` publishes the everyday tools only, and `--tools core,NAME` adds others. Without these options, the MCP catalog and results don't change.
