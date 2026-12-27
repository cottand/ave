import type { MCPServer } from '#lib/api.ts';

// ServerFields is what saving an MCP server sends, before its headers are
// turned into an object.
export type ServerFields = Omit<MCPServer, 'id' | 'headers' | 'signedIn'>;

export type ConnectorId = 'notion' | 'github' | 'google' | 'custom';

export type Connector = {
	id: ConnectorId;
	label: string;
	description: string;
};

export const connectors: Connector[] = [
	{ id: 'notion', label: 'Notion', description: 'Pages and databases, signed in with your Notion account.' },
	{ id: 'github', label: 'GitHub', description: 'Repositories, issues and pull requests, with a personal access token.' },
	{ id: 'google', label: 'Google', description: "Gmail, Calendar, Drive and more, through Google's MCP servers." },
	{ id: 'custom', label: 'Custom', description: 'Any remote MCP server, configured by hand.' }
];

export const blankServer: ServerFields = {
	name: '',
	url: '',
	transport: 'streamable_http',
	authHeader: 'Authorization',
	authPrefix: 'Bearer ',
	secretId: null,
	oauth: false,
	oauthClientId: '',
	oauthScopes: '',
	oauthMetadataUrl: '',
	oauthAuthParams: '',
	disabled: false,
	allowedTools: []
};

export type GoogleService = { id: string; label: string; url: string; scopes: string[] };

const scope = (s: string) => `https://www.googleapis.com/auth/${s}`;
const driveScopes = [scope('drive.readonly'), scope('drive.file')];

// googleServices are Google Workspace's MCP servers and the scopes Google's
// setup guide lists for each.
export const googleServices: GoogleService[] = [
	{
		id: 'gmail',
		label: 'Gmail',
		url: 'https://gmailmcp.googleapis.com/mcp/v1',
		scopes: [scope('gmail.readonly'), scope('gmail.compose'), scope('gmail.modify')]
	},
	{
		id: 'calendar',
		label: 'Calendar',
		url: 'https://calendarmcp.googleapis.com/mcp/v1',
		scopes: [
			scope('calendar.calendarlist.readonly'),
			scope('calendar.events.freebusy'),
			scope('calendar.events.readonly'),
			scope('calendar.events')
		]
	},
	{ id: 'drive', label: 'Drive', url: 'https://drivemcp.googleapis.com/mcp/v1', scopes: driveScopes },
	{
		id: 'docs',
		label: 'Docs',
		url: 'https://docsmcp.googleapis.com/mcp/v1',
		scopes: [...driveScopes, scope('documents.readonly'), scope('documents')]
	},
	{
		id: 'sheets',
		label: 'Sheets',
		url: 'https://sheetsmcp.googleapis.com/mcp/v1',
		scopes: [...driveScopes, scope('spreadsheets.readonly'), scope('spreadsheets')]
	},
	{
		id: 'slides',
		label: 'Slides',
		url: 'https://slidesmcp.googleapis.com/mcp/v1',
		scopes: [...driveScopes, scope('presentations.readonly'), scope('presentations')]
	},
	{
		id: 'tasks',
		label: 'Tasks',
		url: 'https://tasksmcp.googleapis.com/mcp/v1',
		scopes: [scope('tasks.readonly'), scope('tasks')]
	}
];

// googleServer is a Google MCP server. Google has no dynamic client
// registration, so the user brings a client, and its discovery isn't
// reachable from the MCP server's origin, so the metadata is given. Web
// application clients only get a refresh token with offline access.
export function googleServer(service: GoogleService): Partial<ServerFields> {
	return {
		name: service.id,
		url: service.url,
		transport: 'streamable_http',
		oauth: true,
		oauthScopes: service.scopes.join(' '),
		oauthMetadataUrl: 'https://accounts.google.com/.well-known/openid-configuration',
		oauthAuthParams: 'access_type=offline&prompt=consent'
	};
}

// presetServer is the server a connector starts from.
export function presetServer(id: ConnectorId): ServerFields {
	switch (id) {
		case 'notion':
			return { ...blankServer, name: 'notion', url: 'https://mcp.notion.com/mcp', oauth: true };
		case 'github':
			return { ...blankServer, name: 'github', url: 'https://api.githubcopilot.com/mcp/' };
		case 'google':
			return { ...blankServer, ...googleServer(googleServices[0]) };
		case 'custom':
			return { ...blankServer };
	}
}
