#!/usr/bin/env python3
"""Read-only probe of Tailscale's LocalAPI /dns-query endpoint.

This endpoint is intended for debugging/testing and requires LocalAPI write
permission. Run as the configured operator. It is not a DNS server.
"""
import base64
import http.client
import ipaddress
import json
import os
import socket
import struct
import sys
import urllib.parse

SOCKET = os.environ.get("TS_SOCKET")
NAME = os.environ.get("DNS_NAME")
TYPES = [x.strip().upper() for x in os.environ.get("DNS_TYPES", "A,AAAA").split(",") if x.strip()]
if not SOCKET or not NAME:
    raise SystemExit("set TS_SOCKET and DNS_NAME; optional DNS_TYPES defaults to A,AAAA")

class UnixHTTPConnection(http.client.HTTPConnection):
    def __init__(self, path):
        super().__init__("local-tailscaled.sock", timeout=10)
        self.path = path
    def connect(self):
        self.sock = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
        self.sock.settimeout(self.timeout)
        self.sock.connect(self.path)

def read_name(packet, offset):
    labels, pos, end, jumped, seen = [], offset, None, False, set()
    while True:
        if pos >= len(packet):
            raise ValueError("truncated DNS name")
        length = packet[pos]
        if length & 0xC0 == 0xC0:
            if pos + 1 >= len(packet):
                raise ValueError("truncated DNS compression pointer")
            ptr = ((length & 0x3F) << 8) | packet[pos + 1]
            if ptr in seen:
                raise ValueError("DNS compression loop")
            seen.add(ptr)
            if not jumped:
                end = pos + 2
            pos, jumped = ptr, True
            continue
        if length & 0xC0:
            raise ValueError("invalid DNS label encoding")
        pos += 1
        if length == 0:
            if not jumped:
                end = pos
            break
        if pos + length > len(packet):
            raise ValueError("truncated DNS label")
        labels.append(packet[pos:pos + length].decode("ascii", errors="replace"))
        pos += length
    return ".".join(labels), end

def decode_message(raw):
    if len(raw) < 12:
        raise ValueError("short DNS response")
    ident, flags, qd, an, ns, ar = struct.unpack("!HHHHHH", raw[:12])
    pos = 12
    questions = []
    for _ in range(qd):
        qname, pos = read_name(raw, pos)
        qtype, qclass = struct.unpack("!HH", raw[pos:pos + 4]); pos += 4
        questions.append({"name": qname, "type": qtype, "class": qclass})
    answers = []
    for section, count in (("answer", an), ("authority", ns), ("additional", ar)):
        for _ in range(count):
            rrname, pos = read_name(raw, pos)
            if pos + 10 > len(raw):
                raise ValueError("truncated DNS resource record")
            rtype, rclass, ttl, rdlen = struct.unpack("!HHIH", raw[pos:pos + 10]); pos += 10
            data = raw[pos:pos + rdlen]; pos += rdlen
            value = data.hex()
            if rtype == 1 and rdlen == 4:
                value = str(ipaddress.IPv4Address(data))
            elif rtype == 28 and rdlen == 16:
                value = str(ipaddress.IPv6Address(data))
            elif rtype in (2, 5, 12):
                value, _ = read_name(raw, pos - rdlen)
            answers.append({"section": section, "name": rrname, "type": rtype, "class": rclass, "ttl": ttl, "value": value})
    return {"id": ident, "rcode": flags & 0xF, "truncated": bool(flags & 0x0200), "questions": questions, "records": answers}

TYPE_CODES = {"A": 1, "NS": 2, "CNAME": 5, "SOA": 6, "PTR": 12, "MX": 15, "TXT": 16, "AAAA": 28, "SRV": 33}
results = []
for qtype in TYPES:
    if qtype not in TYPE_CODES:
        results.append({"type": qtype, "error": "unsupported by probe"})
        continue
    query = urllib.parse.urlencode({"name": NAME, "type": qtype})
    conn = UnixHTTPConnection(SOCKET)
    try:
        conn.request("GET", "/localapi/v0/dns-query?" + query, headers={"Host": "local-tailscaled.sock"})
        response = conn.getresponse()
        body = response.read()
        if response.status != 200:
            results.append({"type": qtype, "http_status": response.status, "error": body.decode(errors="replace")[:300]})
            continue
        payload = json.loads(body)
        dns = decode_message(base64.b64decode(payload["Bytes"]))
        results.append({"type": qtype, "http_status": response.status, "dns": dns, "resolvers": payload.get("Resolvers", [])})
    except Exception as e:
        results.append({"type": qtype, "error": repr(e)})
    finally:
        conn.close()

print(json.dumps({"name": NAME, "results": results}, indent=2))
if any("http_status" not in r or r.get("http_status") != 200 for r in results):
    sys.exit(1)
