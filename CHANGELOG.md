# KLM changelog

## 0.8.12

### MCP connections

- **Settings → Library** now discovers tools when you save a connection with the required credentials, including after OAuth authorization. For local stdio servers, set a fixed working directory to enable discovery on save.
- If discovery fails, the connection stays saved. Renaming a connection keeps its last known tools when the server is offline. Use **Test connection** to retry.
