#!/usr/bin/env python3
"""Create or update the Cloudflare side of files. Safe to rerun.

    deploy/cloudflare-setup.py check [--hostname files.wallingford.me]
    deploy/cloudflare-setup.py apply --email you@gmail.com [--hostname files.wallingford.me]

Uses a Cloudflare API token from $CLOUDFLARE_API_TOKEN_FILE (default
~/.config/msgarchive/cloudflare-api-token, saved by msgarchive's
deploy/cloudflare-token.sh). The token needs: Account > Cloudflare Tunnel Edit,
Access: Apps and Policies Edit, Access: Organizations, Identity Providers, and
Groups Read; Zone > Zone Read and DNS Edit. The account's Google login in Access
must already exist. `apply`:
  1. a remotely managed tunnel "files", routing the hostname to http://app:8080,
     and its token in ~/docker/files/secrets/cloudflared-token (0600);
  2. a proxied CNAME for the hostname to the tunnel;
  3. an Access self-hosted application on the hostname: Google login, one Allow
     policy for --email;
  4. a second Access application on <hostname>/s/ with a Bypass policy for
     everyone, so share links work without a login (the app checks the token);
  5. ~/docker/files/access.conf (not secret): team domain, the main
     application's AUD tag, the allowed email and the public URL.
Prints no secret. Stdlib only.
"""

from __future__ import annotations

import argparse
import json
import os
import sys
import urllib.error
import urllib.request
from pathlib import Path

API = "https://api.cloudflare.com/client/v4"
TOKEN_FILE = Path(
    os.environ.get(
        "CLOUDFLARE_API_TOKEN_FILE", Path.home() / ".config/msgarchive/cloudflare-api-token"
    )
)
DIR = Path(os.environ.get("FILES_DIR", Path.home() / "docker/files"))
TUNNEL = "files"
ORIGIN = "http://app:8080"


class CF:
    def __init__(self, token: str) -> None:
        self.token = token

    def __call__(self, method: str, path: str, body: dict | None = None) -> dict | list:
        req = urllib.request.Request(
            API + path,
            method=method,
            data=json.dumps(body).encode() if body is not None else None,
            headers={"Authorization": f"Bearer {self.token}", "Content-Type": "application/json"},
        )
        try:
            with urllib.request.urlopen(req, timeout=30) as r:
                data = json.load(r)
        except urllib.error.HTTPError as e:
            data = json.load(e)
            errs = "; ".join(f"{x.get('code')}: {x.get('message')}" for x in data.get("errors", []))
            raise SystemExit(f"{method} {path} -> HTTP {e.code}: {errs}") from None
        return data["result"]


def find_zone(cf: CF, hostname: str) -> dict:
    parts = hostname.split(".")
    for i in range(len(parts) - 1):
        zones = cf("GET", f"/zones?name={'.'.join(parts[i:])}")
        if zones:
            return zones[0]
    raise SystemExit(f"no zone for {hostname} visible to this token (needs Zone Read)")


def check(cf: CF, hostname: str) -> dict:
    zone = find_zone(cf, hostname)
    acct = zone["account"]["id"]
    print(f"zone {zone['name']}")
    state: dict = {"zone": zone, "account": acct}
    org = cf("GET", f"/accounts/{acct}/access/organizations")
    state["team_domain"] = org.get("auth_domain")
    print(f"Zero Trust organization at {state['team_domain']}")
    idps = cf("GET", f"/accounts/{acct}/access/identity_providers")
    state["google"] = next((p for p in idps if p["type"] == "google"), None)
    print(f"Google login in Access: {'yes' if state['google'] else 'no'}")
    tunnels = cf("GET", f"/accounts/{acct}/cfd_tunnel?name={TUNNEL}&is_deleted=false")
    state["tunnel"] = tunnels[0] if tunnels else None
    print(f"tunnel {TUNNEL}: {state['tunnel']['id'] if tunnels else 'not created'}")
    recs = cf("GET", f"/zones/{zone['id']}/dns_records?name={hostname}")
    state["dns"] = recs[0] if recs else None
    print(f"DNS {hostname}: {recs[0]['type'] + ' ' + recs[0]['content'] if recs else 'none'}")
    apps = cf("GET", f"/accounts/{acct}/access/apps")
    state["app"] = next((a for a in apps if a.get("domain") == hostname), None)
    state["share_app"] = next((a for a in apps if a.get("domain") == f"{hostname}/s/"), None)
    print(f"Access app on {hostname}: {state['app']['id'] if state['app'] else 'none'}")
    print(f"Access bypass app on {hostname}/s/: {state['share_app']['id'] if state['share_app'] else 'none'}")
    return state


def ensure_tunnel(cf: CF, acct: str, state: dict, hostname: str) -> str:
    tunnel = state["tunnel"] or cf(
        "POST", f"/accounts/{acct}/cfd_tunnel", {"name": TUNNEL, "config_src": "cloudflare"}
    )
    tid = tunnel["id"]
    cf(
        "PUT",
        f"/accounts/{acct}/cfd_tunnel/{tid}/configurations",
        {
            "config": {
                "ingress": [
                    {"hostname": hostname, "service": ORIGIN},
                    {"service": "http_status:404"},
                ]
            }
        },
    )
    token = cf("GET", f"/accounts/{acct}/cfd_tunnel/{tid}/token")
    secrets = DIR / "secrets"
    secrets.mkdir(mode=0o700, parents=True, exist_ok=True)
    tmp = secrets / ".cloudflared-token.tmp"
    fd = os.open(tmp, os.O_WRONLY | os.O_CREAT | os.O_TRUNC, 0o600)
    with os.fdopen(fd, "w") as f:
        f.write(str(token).strip() + "\n")
    os.replace(tmp, secrets / "cloudflared-token")
    print(f"tunnel {tid}: ingress {hostname} -> {ORIGIN}; token in {secrets}/cloudflared-token")
    return tid


def ensure_dns(cf: CF, zone_id: str, state: dict, hostname: str, tid: str) -> None:
    rec = {"type": "CNAME", "name": hostname, "content": f"{tid}.cfargotunnel.com", "proxied": True}
    if state["dns"] is None:
        cf("POST", f"/zones/{zone_id}/dns_records", rec)
    elif state["dns"]["type"] != "CNAME" or state["dns"]["content"] != rec["content"]:
        raise SystemExit(f"{hostname} already has {state['dns']['type']} {state['dns']['content']}")
    print(f"DNS {hostname} CNAME {rec['content']} (proxied)")


def upsert_app(cf: CF, acct: str, existing: dict | None, body: dict) -> dict:
    if existing is None:
        return cf("POST", f"/accounts/{acct}/access/apps", body)
    return cf("PUT", f"/accounts/{acct}/access/apps/{existing['id']}", body)


def ensure_apps(cf: CF, acct: str, state: dict, hostname: str, email: str) -> dict:
    app = upsert_app(
        cf,
        acct,
        state["app"],
        {
            "name": "files",
            "type": "self_hosted",
            "domain": hostname,
            "session_duration": "24h",
            "allowed_idps": [state["google"]["id"]],
            "auto_redirect_to_identity": True,
            "app_launcher_visible": False,
            "policies": [
                {
                    "name": "owner only",
                    "decision": "allow",
                    "include": [{"email": {"email": email}}],
                }
            ],
        },
    )
    print(f"Access app {app['id']} on {hostname}")
    share = upsert_app(
        cf,
        acct,
        state["share_app"],
        {
            "name": "files share links",
            "type": "self_hosted",
            "domain": f"{hostname}/s/",
            "session_duration": "24h",
            "app_launcher_visible": False,
            "policies": [
                {
                    "name": "anyone (the app checks the token)",
                    "decision": "bypass",
                    "include": [{"everyone": {}}],
                }
            ],
        },
    )
    print(f"Access bypass app {share['id']} on {hostname}/s/")
    return app


def write_conf(team: str, aud: str, email: str, hostname: str) -> None:
    lines = {
        "CF_ACCESS_TEAM_DOMAIN": team,
        "CF_ACCESS_AUD": aud,
        "ALLOWED_EMAILS": email,
        "PUBLIC_URL": f"https://{hostname}",
    }
    path = DIR / "access.conf"
    tmp = path.with_suffix(".tmp")
    tmp.write_text(
        "# Written by deploy/cloudflare-setup.py; read by compose.yaml. Not secret.\n"
        + "".join(f"{k}={v}\n" for k, v in lines.items())
    )
    os.replace(tmp, path)
    print(f"wrote {path}")


def main() -> None:
    p = argparse.ArgumentParser()
    p.add_argument("command", choices=["check", "apply"])
    p.add_argument("--hostname", default="files.wallingford.me")
    p.add_argument("--email", help="the one Google account Access lets in (apply)")
    a = p.parse_args()
    if not TOKEN_FILE.exists():
        sys.exit(f"{TOKEN_FILE} is missing; save a Cloudflare API token there first")
    cf = CF(TOKEN_FILE.read_text().strip())
    state = check(cf, a.hostname)
    if a.command == "check":
        return
    if not a.email:
        sys.exit("apply needs --email")
    if not state.get("team_domain"):
        sys.exit("no Zero Trust organization on this account yet")
    if state["google"] is None:
        sys.exit("no Google login in Access yet")
    acct = state["account"]
    tid = ensure_tunnel(cf, acct, state, a.hostname)
    ensure_dns(cf, state["zone"]["id"], state, a.hostname, tid)
    app = ensure_apps(cf, acct, state, a.hostname, a.email.lower())
    write_conf(state["team_domain"], app["aud"], a.email.lower(), a.hostname)


if __name__ == "__main__":
    main()
