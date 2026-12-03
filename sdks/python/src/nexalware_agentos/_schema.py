"""Turn a Python function's type hints and docstring into a tool's JSON Schema."""

from __future__ import annotations

import dataclasses
import enum
import inspect
import re
import types
import typing
from collections.abc import Callable, Mapping, Sequence
from typing import Any, Literal, get_args, get_origin, get_type_hints

MAX_DEPTH = 6
_SECTION = re.compile(
    r"^\s*(Args|Arguments|Parameters|Returns|Raises|Yields|Examples?|Notes?):\s*$"
)
_ARG = re.compile(r"^(\s*)(\*{0,2}\w+)\s*(\([^)]*\))?\s*:\s*(.*)$")


class ToolDefinitionError(TypeError):
    """A function cannot be used as a tool, with what to change."""


def describe(fn: Callable[..., Any]) -> tuple[str, dict[str, str]]:
    """Return a function's summary and its argument descriptions from a Google-style docstring."""
    doc = inspect.getdoc(fn) or ""
    summary: list[str] = []
    args: dict[str, str] = {}
    section: str | None = None
    current: str | None = None
    indent = 0
    for line in doc.splitlines():
        heading = _SECTION.match(line)
        if heading:
            section, current = heading.group(1), None
            continue
        if section is None:
            summary.append(line)
            continue
        if section not in ("Args", "Arguments", "Parameters"):
            continue
        match = _ARG.match(line)
        if match and (current is None or len(match.group(1)) <= indent):
            indent = len(match.group(1))
            current = match.group(2).lstrip("*")
            args[current] = match.group(4).strip()
        elif current is not None and line.strip():
            args[current] = (args[current] + " " + line.strip()).strip()
    return " ".join(" ".join(summary).split()), args


def parameters(fn: Callable[..., Any], context_type: type) -> tuple[dict[str, Any], str | None]:
    """Return the JSON Schema of a function's arguments and the name of its context parameter."""
    name = getattr(fn, "__name__", "tool")
    try:
        hints = get_type_hints(fn)
    except Exception as error:
        raise ToolDefinitionError(
            f"tool {name!r}: its type hints cannot be read: {error}"
        ) from None
    _, docs = describe(fn)
    properties: dict[str, Any] = {}
    required: list[str] = []
    context: str | None = None
    for param in inspect.signature(fn).parameters.values():
        if param.kind in (param.VAR_POSITIONAL, param.VAR_KEYWORD):
            raise ToolDefinitionError(
                f"tool {name!r}: *{param.name} and **{param.name} cannot be tool arguments; "
                "list each argument by name"
            )
        hint = hints.get(param.name, Any)
        if hint is context_type:
            context = param.name
            continue
        schema = _schema(hint, f"{name}({param.name})", 0)
        if docs.get(param.name):
            schema = {**schema, "description": docs[param.name]}
        if param.default is inspect.Parameter.empty:
            required.append(param.name)
        properties[param.name] = schema
    result: dict[str, Any] = {
        "type": "object",
        "properties": properties,
        "additionalProperties": False,
    }
    if required:
        result["required"] = required
    return result, context


def _schema(hint: Any, where: str, depth: int) -> dict[str, Any]:
    """Return the JSON Schema of one type."""
    if depth > MAX_DEPTH:
        raise ToolDefinitionError(f"{where}: types nest too deeply")
    if hint is Any or hint is object:
        return {}
    if hint is type(None) or hint is None:
        return {"type": "null"}
    simple = {str: "string", bool: "boolean", int: "integer", float: "number"}
    if hint in simple:
        return {"type": simple[hint]}
    origin, args = get_origin(hint), get_args(hint)
    if origin is typing.Annotated:
        return _schema(args[0], where, depth)
    if origin is Literal:
        return {"enum": list(args)}
    if origin in (typing.Union, types.UnionType):
        options = [_schema(a, where, depth + 1) for a in args]
        return {"anyOf": options}
    if isinstance(hint, type) and issubclass(hint, enum.Enum):
        return {"enum": [m.value for m in hint]}
    if origin in (list, tuple, set, frozenset, Sequence) or hint in (list, tuple, set):
        items = [a for a in args if a is not Ellipsis]
        schema: dict[str, Any] = {"type": "array"}
        if items:
            schema["items"] = _schema(items[0], where, depth + 1)
        return schema
    if origin in (dict, Mapping) or hint is dict:
        if args and args[0] is not str:
            raise ToolDefinitionError(f"{where}: dictionary keys must be str")
        schema = {"type": "object"}
        if len(args) == 2:
            schema["additionalProperties"] = _schema(args[1], where, depth + 1)
        return schema
    if dataclasses.is_dataclass(hint) and isinstance(hint, type):
        return _record(hint, {f.name: f for f in dataclasses.fields(hint)}, where, depth)
    if typing.is_typeddict(hint):
        return _record(hint, None, where, depth)
    raise ToolDefinitionError(
        f"{where}: type {getattr(hint, '__name__', hint)!r} is not supported; use str, int, float, "
        "bool, list, dict, Literal, an Enum, a dataclass or a TypedDict"
    )


def _record(
    hint: type, fields: dict[str, dataclasses.Field[Any]] | None, where: str, depth: int
) -> dict[str, Any]:
    """Return the JSON Schema of a dataclass or TypedDict."""
    hints = get_type_hints(hint)
    properties = {key: _schema(value, f"{where}.{key}", depth + 1) for key, value in hints.items()}
    if fields is None:
        required = sorted(getattr(hint, "__required_keys__", hints))
    else:
        missing = dataclasses.MISSING
        required = [
            key
            for key, f in fields.items()
            if f.default is missing and f.default_factory is missing
        ]
    schema: dict[str, Any] = {"type": "object", "properties": properties}
    if required:
        schema["required"] = required
    return schema


def convert(value: Any, hint: Any) -> Any:
    """Turn checked JSON arguments into the Python values a function's hints ask for."""
    if value is None:
        return None
    origin, args = get_origin(hint), get_args(hint)
    if origin is typing.Annotated:
        return convert(value, args[0])
    if origin in (typing.Union, types.UnionType):
        for option in args:
            if option is not type(None):
                try:
                    return convert(value, option)
                except (TypeError, ValueError):
                    continue
        return value
    if isinstance(hint, type) and issubclass(hint, enum.Enum):
        return hint(value)
    if hint is float and isinstance(value, int):
        return float(value)
    if origin in (list, Sequence) and isinstance(value, list):
        return [convert(v, args[0]) if args else v for v in value]
    if origin is tuple and isinstance(value, list):
        return tuple(convert(v, args[0]) if args else v for v in value)
    if origin in (set, frozenset) and isinstance(value, list):
        return origin(convert(v, args[0]) if args else v for v in value)
    if origin in (dict, Mapping) and isinstance(value, dict) and len(args) == 2:
        return {k: convert(v, args[1]) for k, v in value.items()}
    if dataclasses.is_dataclass(hint) and isinstance(hint, type) and isinstance(value, dict):
        hints = get_type_hints(hint)
        return hint(**{k: convert(v, hints.get(k, Any)) for k, v in value.items()})
    return value
