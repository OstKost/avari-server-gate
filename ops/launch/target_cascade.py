#!/usr/bin/env python3
"""Return explicit target cascade settings for the launch cluster."""
ENTRY = "rivendell"

def target_cascade(secrets):
    node = secrets["nodes"][ENTRY]
    t = node.get("target_cascade")
    if not t:
        raise RuntimeError("target_cascade section missing from secrets")
    return t
