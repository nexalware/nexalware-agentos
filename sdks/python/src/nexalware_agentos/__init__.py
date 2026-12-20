"""Nexalware AgentOS: the open-source agent OS. This is its Python SDK.

gRPC, which the SDK uses to talk to the engine, prints info lines such as
"Other threads are currently calling into gRPC, skipping fork() handlers"
whenever a program is started, for example when a sign-in opens the browser.
They look like crashes, so the SDK sets GRPC_VERBOSITY to ERROR before gRPC
starts. Real gRPC errors are still shown, and a GRPC_VERBOSITY you set yourself
is kept.
"""

import os

os.environ.setdefault("GRPC_VERBOSITY", "ERROR")

from nexalware_agentos import actions, agents, audio, driver, mcp, models, toolbox
from nexalware_agentos._engine import Engine
from nexalware_agentos._status import EngineStatus, status
from nexalware_agentos.agents import (
    Agent,
    AgentAdvice,
    AgentEvent,
    AgentReply,
    AgentRun,
    AgentTool,
    Approval,
    ApprovalRequest,
    AsyncAgentRun,
    CrewAgentSummary,
    Notice,
    Plan,
    PlanTask,
    Tool,
    ToolContext,
    ToolDefinitionError,
    ask_in_terminal,
    tell_in_terminal,
    tool,
)
from nexalware_agentos.audio import Voice
from nexalware_agentos.driver import Driver
from nexalware_agentos.errors import EngineUnavailableError, NexalwareError
from nexalware_agentos.mcp import (
    MCP,
    McpProblem,
    McpResult,
    McpTool,
    McpToolFailed,
    SignIn,
    SignInRequest,
    finish_sign_in,
    open_in_browser,
    sign_ins,
)
from nexalware_agentos.models import Image, Labels, Message, Reply, Usage

__all__ = [
    "MCP",
    "Agent",
    "AgentAdvice",
    "AgentEvent",
    "AgentReply",
    "AgentRun",
    "AgentTool",
    "Approval",
    "ApprovalRequest",
    "AsyncAgentRun",
    "CrewAgentSummary",
    "Driver",
    "Engine",
    "EngineStatus",
    "EngineUnavailableError",
    "Image",
    "Labels",
    "McpProblem",
    "McpResult",
    "McpTool",
    "McpToolFailed",
    "Message",
    "NexalwareError",
    "Notice",
    "Plan",
    "PlanTask",
    "Reply",
    "SignIn",
    "SignInRequest",
    "Tool",
    "ToolContext",
    "ToolDefinitionError",
    "Usage",
    "Voice",
    "actions",
    "agents",
    "ask_in_terminal",
    "audio",
    "driver",
    "finish_sign_in",
    "mcp",
    "models",
    "open_in_browser",
    "sign_ins",
    "status",
    "tell_in_terminal",
    "tool",
    "toolbox",
]
