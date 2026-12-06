import { describe, expect, it } from 'vitest';
import { connectLinks } from './connectLinks';

describe('links that add this CoDNA to an AI tool', () => {
  const url = 'https://acme.codna.me/mcp';
  const links = connectLinks(url, 'Acme & Sons', 'acme-sons');

  it('opens Claude’s add-connector dialog with the name and address filled in', () => {
    const u = new URL(links.claude);
    expect(u.origin + u.pathname).toBe('https://claude.ai/customize/connectors');
    expect(u.searchParams.get('modal')).toBe('add-custom-connector');
    expect(u.searchParams.get('connectorName')).toBe('Acme & Sons');
    expect(u.searchParams.get('connectorUrl')).toBe(url);
    expect(new URL(links.claudeAdmin).pathname).toBe('/admin-settings/connectors');
  });

  it('gives Cursor the address as base64 JSON, under the server’s name', () => {
    const u = new URL(links.cursor);
    expect(u.protocol).toBe('cursor:');
    expect(u.searchParams.get('name')).toBe('acme-sons');
    expect(JSON.parse(atob(u.searchParams.get('config')!))).toEqual({ url });
    expect(JSON.parse(links.cursorConfig)).toEqual({ mcpServers: { 'acme-sons': { url } } });
  });

  it('gives VS Code an http server by name', () => {
    expect(links.vscode.startsWith('vscode:mcp/install?')).toBe(true);
    const config = JSON.parse(decodeURIComponent(links.vscode.slice('vscode:mcp/install?'.length)));
    expect(config).toEqual({ name: 'acme-sons', type: 'http', url });
    expect(JSON.parse(links.vscodeConfig)).toEqual(config);
  });

  it('keeps a name that is not Latin-1 out of the base64', () => {
    // The organisation's name goes only where it is URL-encoded; the base64
    // holds the address alone, so a Georgian name cannot break it.
    const ka = connectLinks(url, 'ცოდნა', 'codna');
    expect(new URL(ka.claude).searchParams.get('connectorName')).toBe('ცოდნა');
    expect(JSON.parse(atob(new URL(ka.cursor).searchParams.get('config')!))).toEqual({ url });
  });

  it('carries no token or secret', () => {
    for (const link of Object.values(links)) expect(link).not.toMatch(/token|secret|password/i);
  });
});
