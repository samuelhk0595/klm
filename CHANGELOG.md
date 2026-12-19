# KLM changelog

<!-- Add new releases first, using a level-two heading with the exact version (no v prefix). -->

## 0.8.12

### Agent editor

- Edit identity and execution settings side by side in a wider dialog. Switch between General, Prompt, Skills, MCP connections and any linked graphs without losing your draft.
- Search skills, inspect connections and select individual tools with the same Library picker used in chat.
- Expand a prompt into a full-screen document and preview its Markdown formatting. Press **Esc** or choose **Collapse** to return to the form with your text and selection intact.

### MCP connections

- **Settings → Library** now discovers tools when you save a connection with the required credentials, including after OAuth authorization. For local stdio servers, set a fixed working directory to enable discovery on save.
- If discovery fails, the connection stays saved. Renaming a connection keeps its last known tools when the server is offline. Use **Test connection** to retry.

### Release notes

- Open **Settings → About → Release notes** to read the changes bundled with the client, even when GitHub is unavailable. GitHub releases now use the same changelog.
