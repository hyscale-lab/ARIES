"""Align the pinned Hermes's ACP adapter with the route ARIES measures.

ARIES's voice-frontend mode lets qwen-audio-agent's Gateway start Hermes over
ACP (`hermes acp`). Three things in the pinned adapter differ from the
`hermes gateway` route ARIES uses everywhere else:

1. `initialize` does not advertise HTTP or SSE MCP support, although
   `session/new` already registers such servers. The Gateway refuses a
   backend that cannot take its HTTP coordination server.
2. Every ACP session enables the fixed `hermes-acp` toolset (web, browser,
   memory, delegation, ...), ignoring the config. The gateway route resolves
   `platform_toolsets.api_server` and `agent.disabled_toolsets`, which is
   how ARIES withholds sandbox tools, subagents and web search. This makes
   ACP sessions resolve the same settings, keeping `hermes-acp` only when the
   config names none. Registering session MCP servers (the Gateway's
   coordination server) re-expands the agent's toolsets with the same
   `or ["hermes-acp"]` fallback, which would turn an explicitly empty list
   back into `hermes-acp`; that fallback now applies only to None too.
3. ACP builds `AIAgent` without `max_iterations`, so its turn budget is the
   constructor's unlimited default. The gateway route resolves
   `agent.max_turns` (bridged through HERMES_MAX_ITERATIONS) with
   `resolve_turn_limit`; ACP sessions now pass the same value.

Every anchor is checked before anything is written, and a missing anchor
exits non-zero, so a moved pin fails the build instead of silently changing
the tool surface. A second run finds the edits present and changes nothing.
"""

import sys

ROOT = sys.argv[1] if len(sys.argv) > 1 else "/opt/hermes"

EDITS = (
    (
        "acp_adapter/server.py",
        "from acp.schema import (\n",
        "from acp.schema import McpCapabilities\nfrom acp.schema import (\n",
    ),
    (
        "acp_adapter/server.py",
        "                load_session=True,\n                prompt_capabilities=PromptCapabilities(image=True),\n",
        "                load_session=True,\n                mcp_capabilities=McpCapabilities(http=True, sse=True),\n"
        "                prompt_capabilities=PromptCapabilities(image=True),\n",
    ),
    (
        "acp_adapter/session.py",
        '    for name in list(toolsets or ["hermes-acp"]):\n',
        '    for name in list(["hermes-acp"] if toolsets is None else toolsets):\n',
    ),
    (
        "acp_adapter/session.py",
        '            "enabled_toolsets": _expand_acp_enabled_toolsets(\n                ["hermes-acp"],\n',
        '            "enabled_toolsets": _expand_acp_enabled_toolsets(\n'
        '                _aries_platform_toolsets(config),\n',
    ),
    (
        "acp_adapter/session.py",
        '            "quiet_mode": True,\n            "session_id": session_id,\n',
        '            "quiet_mode": True,\n'
        '            "disabled_toolsets": (config.get("agent") or {}).get("disabled_toolsets"),\n'
        '            "session_id": session_id,\n',
    ),
    (
        "acp_adapter/session.py",
        "def _expand_acp_enabled_toolsets(\n",
        'def _aries_platform_toolsets(config):\n'
        '    """The api_server toolsets the config names, or None for the ACP default."""\n'
        '    toolsets = (config.get("platform_toolsets") or {}).get("api_server")\n'
        '    return list(toolsets) if isinstance(toolsets, list) else None\n'
        "\n\n"
        'def _aries_max_iterations(config):\n'
        '    """The gateway route\'s turn budget: agent.max_turns, else HERMES_MAX_ITERATIONS."""\n'
        '    from hermes_cli.config import resolve_turn_limit\n'
        '    raw = (config.get("agent") or {}).get("max_turns")\n'
        '    return resolve_turn_limit(os.getenv("HERMES_MAX_ITERATIONS") if raw is None else raw)\n'
        "\n\n"
        "def _expand_acp_enabled_toolsets(\n",
    ),
    (
        "acp_adapter/session.py",
        '            "session_db": self._get_db(),\n',
        '            "max_iterations": _aries_max_iterations(config),\n'
        '            "session_db": self._get_db(),\n',
    ),
    (
        "acp_adapter/server.py",
        '                getattr(state.agent, "enabled_toolsets", None) or ["hermes-acp"],\n'
        "                mcp_server_names=[server.name for server in mcp_servers],\n",
        '                (["hermes-acp"] if getattr(state.agent, "enabled_toolsets", None) is None\n'
        "                 else state.agent.enabled_toolsets),\n"
        "                mcp_server_names=[server.name for server in mcp_servers],\n",
    ),
)


def main():
    contents = {}
    for path, anchor, replacement in EDITS:
        full = ROOT + "/" + path
        if full not in contents:
            with open(full, encoding="utf-8") as handle:
                contents[full] = handle.read()
        text = contents[full]
        if replacement in text:
            continue
        if text.count(anchor) != 1:
            sys.stderr.write("ARIES ACP seam: anchor not found exactly once in %s: %r\n" % (path, anchor[:60]))
            sys.exit(1)
        contents[full] = text.replace(anchor, replacement)
    for full, text in contents.items():
        with open(full, "w", encoding="utf-8") as handle:
            handle.write(text)


if __name__ == "__main__":
    main()
