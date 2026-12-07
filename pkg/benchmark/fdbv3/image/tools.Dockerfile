# FDB-v3 task sandbox: upstream's mock tools behind an MCP server.
ARG BASE
FROM ${BASE}
ARG MCP_VERSION
ENV PYTHONDONTWRITEBYTECODE=1 PIP_NO_CACHE_DIR=1 PIP_DISABLE_PIP_VERSION_CHECK=1
RUN pip install "mcp==${MCP_VERSION}"
COPY mock_apis.py latency_injector.py /opt/fdbv3/upstream/
COPY tool_server.py /opt/fdbv3/tool_server.py
RUN mkdir -p /workspace && python -I -c "import sys; sys.path.insert(0, '/opt/fdbv3/upstream'); import mock_apis, mcp.server.fastmcp"
WORKDIR /workspace
