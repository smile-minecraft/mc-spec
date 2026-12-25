=== SECTION 0 ===
path: Java Edition protocol
section: 
anchor: 
depth: 0
lines: 1
summary: The Java Edition protocol is a binary protocol over TCP. It was originally documented on wiki.vg.
source: wiki.vg (integrated into minecraft.wiki)
source_url: https://minecraft.wiki/w/Java_Edition_protocol
license: CC BY-SA 3.0
tier: secondary
--- content ---
The **Java Edition protocol** is a binary protocol over TCP. It was originally documented on wiki.vg.
--- end ---

=== SECTION 1 ===
path: Java Edition protocol > Data types
section: Data types
anchor: Data_types
depth: 1
lines: 7
summary: Primitive data types
source: wiki.vg (integrated into minecraft.wiki)
source_url: https://minecraft.wiki/w/Java_Edition_protocol#Data_types
license: CC BY-SA 3.0
tier: secondary
--- content ---
**Primitive data types**

| Type | Size | Notes |
| --- | --- | --- |
| Boolean | 1 byte | Either 0x00 or 0x01 |
| VarInt | 1-5 bytes | Variable length integer |
| String | VarInt + n bytes | UTF-8 encoded |
--- end ---

=== SECTION 2 ===
path: Java Edition protocol > Handshake
section: Handshake
anchor: Handshake
depth: 1
lines: 15
summary: The handshake packet is sent by the client before anything else.
source: wiki.vg (integrated into minecraft.wiki)
source_url: https://minecraft.wiki/w/Java_Edition_protocol#Handshake
license: CC BY-SA 3.0
tier: secondary
--- content ---
The handshake packet is sent by the client before anything else.

| Packet ID | State | Bound To | Field Name | Field Type | Notes |
| --- | --- | --- | --- | --- | --- |
| 0x00 | Handshaking | Serverbound | Protocol Version | VarInt | 754 for 1.16.5 |
| 0x00 | Handshaking | Serverbound | Server Address | String | Hostname of the server |

A minimal encoder:

```python
import struct

def handshake(protocol, host, port):
    return b"\x00" + varint(protocol) + string(host) + struct.pack(">H", port)
```
--- end ---

=== SECTION 3 ===
path: Java Edition protocol > Handshake > Compression
section: Handshake > Compression
anchor: Compression
depth: 2
lines: 1
summary: See zlib for the container format.
source: wiki.vg (integrated into minecraft.wiki)
source_url: https://minecraft.wiki/w/Java_Edition_protocol#Compression
license: CC BY-SA 3.0
tier: secondary
--- content ---
See zlib for the container format.
--- end ---
