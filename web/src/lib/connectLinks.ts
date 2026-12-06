// Links that add this CoDNA to an AI tool in one step, with its address
// filled in. Each carries the address and a name and nothing else: no token,
// since CoDNA gives none, and the tool signs the person in itself.

export interface ConnectLinks {
  /** claude.ai's Add custom connector dialog, with name and address filled in. */
  claude: string;
  /** The same dialog in a Team or Enterprise organisation's settings, for an Owner. */
  claudeAdmin: string;
  /** Cursor's install prompt for an MCP server. */
  cursor: string;
  /** VS Code's install prompt for an MCP server. */
  vscode: string;
  /** What `code --add-mcp` takes, for a terminal. */
  vscodeConfig: string;
  /** An entry for Cursor's mcp.json, for doing it by hand. */
  cursorConfig: string;
}

/** Base64 of a string's UTF-8 bytes: btoa alone refuses anything past Latin-1. */
function base64(text: string): string {
  let bytes = '';
  for (const b of new TextEncoder().encode(text)) bytes += String.fromCharCode(b);
  return btoa(bytes);
}

/**
 * The links for the CoDNA at `url`. `title` is what a person sees it called
 * (the organisation's name) and `name` is the same in a form a config file and
 * a shell take: lower-case letters, digits and hyphens.
 */
export function connectLinks(url: string, title: string, name: string): ConnectLinks {
  const prefill = `modal=add-custom-connector&connectorName=${encodeURIComponent(title)}&connectorUrl=${encodeURIComponent(url)}`;
  const vscodeConfig = JSON.stringify({ name, type: 'http', url });
  return {
    claude: `https://claude.ai/customize/connectors?${prefill}`,
    claudeAdmin: `https://claude.ai/admin-settings/connectors?${prefill}`,
    cursor: `cursor://anysphere.cursor-deeplink/mcp/install?name=${encodeURIComponent(name)}&config=${encodeURIComponent(base64(JSON.stringify({ url })))}`,
    vscode: `vscode:mcp/install?${encodeURIComponent(vscodeConfig)}`,
    vscodeConfig,
    cursorConfig: JSON.stringify({ mcpServers: { [name]: { url } } }),
  };
}
