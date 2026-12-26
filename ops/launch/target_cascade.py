#!/usr/bin/env python3
"""Return explicit target cascade settings for the launch cluster."""
ENTRY = "mirkwood"


def primary_entry(secrets):
    nodes = secrets.get("nodes", {})
    for name, node in nodes.items():
        if node.get("role") == "entry" and node.get("primary"):
            return name
    for name, node in nodes.items():
        if node.get("role") == "entry":
            return name
    raise RuntimeError("entry node missing from secrets")


def target_cascade(secrets, entry=None):
    entry = entry or primary_entry(secrets)
    node = secrets["nodes"][entry]
    t = node.get("target_cascade")
    if not t:
        raise RuntimeError(f"target_cascade section missing from secrets for {entry}")
    return t
