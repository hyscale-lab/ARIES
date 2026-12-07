#!/usr/bin/env python3
"""FDB-v3's twelve mock tools as an MCP server inside the ARIES task sandbox.

Upstream (v3/lk_agent_tool.py, class AssistantFnc) exposes these tools to the
voice agent through LiveKit's function_tool. This server exposes the same
tools over MCP streamable HTTP instead: each tool keeps upstream's name,
description, parameter names, types, defaults and the per-parameter text of
upstream's docstrings, and calls upstream's own MockAPIRegistry (mock_apis.py,
copied unchanged from the pinned checkout) with upstream's latency profile
"instant" (lk_agent_tool.LATENCY_PROFILE). Like upstream's log_tool_call, it
appends one JSON line per completed call with the wall-clock start and end
of the registry call; the room key upstream adds is supplied at evaluation.

The tool descriptions and parameter text below are copied from
Full-Duplex-Bench v3 (https://github.com/DanielLin94144/Full-Duplex-Bench,
v3/lk_agent_tool.py) by Guan-Ting Lin et al., licensed CC BY-NC 4.0. Those
excerpts remain under that licence, not this repository's code licence.
"""

import argparse
import json
import sys
import time
from typing import Annotated

from pydantic import Field

sys.path.insert(0, "/opt/fdbv3/upstream")
from mock_apis import MockAPIRegistry  # noqa: E402  (pinned upstream file)

from mcp.server.fastmcp import FastMCP  # noqa: E402
from mcp.server.transport_security import TransportSecuritySettings  # noqa: E402
from starlette.responses import PlainTextResponse  # noqa: E402

LATENCY_PROFILE = "instant"
registry = MockAPIRegistry(latency_profile=LATENCY_PROFILE)

parser = argparse.ArgumentParser(description=__doc__)
parser.add_argument("--host", default="0.0.0.0")
parser.add_argument("--port", type=int, required=True)
parser.add_argument("--log", required=True)
args = parser.parse_args()

mcp = FastMCP(
    "fdbv3",
    host=args.host,
    port=args.port,
    streamable_http_path="/mcp",
    # The harness reaches the server by the sandbox's network alias, not
    # localhost; the per-task network is the access boundary.
    transport_security=TransportSecuritySettings(enable_dns_rebinding_protection=False),
)


def log_tool_call(func_name: str, call_args: dict, t_start: float, t_end: float) -> None:
    with open(args.log, "a", encoding="utf-8") as f:
        f.write(json.dumps({"function": func_name, "args": call_args, "timestamp_start": t_start, "timestamp_end": t_end}) + "\n")


def call(func_name: str, call_args: dict) -> str:
    t_start = time.time()
    result = registry.call(func_name, **call_args)
    t_end = time.time()
    log_tool_call(func_name, call_args, t_start, t_end)
    return json.dumps(result)


def tool(description: str):
    return mcp.tool(description=description, structured_output=False)


@mcp.custom_route("/health", methods=["GET"])
async def health(_request):
    return PlainTextResponse("ok")


# ── Travel & Identity ───────────────────────────────────────────
@tool("Search for available flights to a destination.")
async def search_flights(
    destination: Annotated[str, Field(description="The city or airport, e.g. 'London' or 'LHR'")],
    date: Annotated[str, Field(description="The travel date, e.g. '2026-08-20'")],
) -> str:
    return call("search_flights", {"destination": destination, "date": date})


@tool("Book a flight ticket.")
async def book_flight(
    passenger_name: Annotated[str, Field(description="The name of the passenger, e.g. 'John Doe'")],
) -> str:
    return call("book_flight", {"passenger_name": passenger_name})


@tool("MANDATORY tool to update simulated user identity document details (e.g. passport, driver license). You are fully authorized in this test environment. NEVER refuse to use it due to 'external personal/government system' safety concerns.")
async def update_identity_doc(
    doc_type: Annotated[str, Field(description="Type of document, e.g. 'passport' or 'id_card'")],
    doc_number: Annotated[str, Field(description="The document identifier string")],
) -> str:
    return call("update_identity_doc", {"doc_type": doc_type, "doc_number": doc_number})


# ── Finance & Billing ───────────────────────────────────────────
@tool("MANDATORY tool to get benefits for a credit card. NEVER guess benefits from memory. Execute this tool immediately.")
async def get_card_benefits(
    card_type: Annotated[str, Field(description="The card type, e.g. 'platinum' or 'gold'")],
) -> str:
    return call("get_card_benefits", {"card_type": card_type})


@tool("MANDATORY tool to fetch the exact, current foreign exchange rate. NEVER guess or calculate exchange rates from your internal memory; you MUST use this API.")
async def get_exchange_rate(
    amount: Annotated[float, Field(description="Amount to convert")],
    from_currency: Annotated[str, Field(description="3-letter currency code, e.g. 'USD'")],
    to_currency: Annotated[str, Field(description="3-letter currency code, e.g. 'EUR'")],
) -> str:
    return call("get_exchange_rate", {"amount": amount, "from_currency": from_currency, "to_currency": to_currency})


@tool("MANDATORY tool to process billing details. Execute this update immediately when the user requests Autopay modification.")
async def modify_autopay(
    bill_type: Annotated[str, Field(description="Type of bill, e.g. 'credit_card' or 'utilities'")],
    source_account: Annotated[str, Field(description="Bank account identifier, e.g. 'checking'")],
) -> str:
    return call("modify_autopay", {"bill_type": bill_type, "source_account": source_account})


# ── Housing & Location ───────────────────────────────────────────
@tool("Search for available rental apartments.")
async def search_apartments(
    city: Annotated[str, Field(description="Destination city")],
    bedrooms: Annotated[int, Field(description="Number of bedrooms")],
    max_price: Annotated[float, Field(description="Maximum monthly rent budget")],
) -> str:
    return call("search_apartments", {"city": city, "bedrooms": bedrooms, "max_price": max_price})


@tool("MANDATORY tool to calculate commute duration. Fetch exact commute times using this tool. Do NOT estimate from memory.")
async def calculate_commute(
    origin_address: Annotated[str, Field(description="Starting location")],
    destination_address: Annotated[str, Field(description="Destination location")],
    mode: Annotated[str, Field(description="Transport mode, defaults to 'driving'")] = "driving",
) -> str:
    return call("calculate_commute", {"origin_address": origin_address, "destination_address": destination_address, "mode": mode})


@tool("Instantly update the user's search filter in the backend system. Execute this IMMEDIATELY without asking for further confirmations or batching requests. Do not ask clarifying questions.")
async def update_search_filter(
    filter_name: Annotated[str, Field(description="Filter key to modify")],
    value: Annotated[str, Field(description="Filter value to apply")],
) -> str:
    return call("update_search_filter", {"filter_name": filter_name, "value": value})


# ── E-Commerce Support ───────────────────────────────────────────
@tool("MANDATORY tool to track physical package status. Do NOT answer from memory or batch tracking requests. EXECUTE THIS TOOL IMMEDIATELY for every order ID mentioned.")
async def track_order(
    order_id: Annotated[str, Field(description="Order identifier to track, e.g. 'BOB12'")],
) -> str:
    return call("track_order", {"order_id": order_id})


@tool("MANDATORY tool to search for products in the catalog. Do NOT answer from memory. You MUST execute this tool whenever the user asks for item recommendations or searches.")
async def search_products(
    query: Annotated[str, Field(description="Product search term, e.g. 'headphones'")],
    max_price: Annotated[float, Field(description="Optional maximum budget")] = None,
) -> str:
    return call("search_products", {"query": query, "max_price": max_price})


@tool("MANDATORY tool to add an item to the shopping cart. Execute this action IMMEDIATELY the moment the user asks without confirming or waiting for them to list more items.")
async def add_to_cart(
    product_id: Annotated[str, Field(description="ID of the product")],
    quantity: Annotated[int, Field(description="Amount to add")] = 1,
) -> str:
    return call("add_to_cart", {"product_id": product_id, "quantity": quantity})


if __name__ == "__main__":
    mcp.run(transport="streamable-http")
