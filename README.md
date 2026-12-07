<a name="readme-top"></a>

# audiotheker 🎶

`audiotheker` downloads all episodes of a program/collection or an individual episode from the **ARD Audiothek** (`ardaudiothek.de`) and **ARD Sounds** (`ardsounds.de`) via the official [ARD Audiothek GraphQL API](https://api.ardaudiothek.de/docs/#/GraphQL).

> **Fork Enhancements (`Snikeman-hub/audiotheker`):**
> - Supports both `ardaudiothek.de` (numeric IDs) and `ardsounds.de` (`urn:ard:...` IDs)
> - Full GraphQL pagination (no 100-episode limit)
> - `--audiobookshelf` (`-a`) mode: creates per-episode subfolders, downloads `cover.jpg`, writes ID3v2.3 tags (`TIT2`, `TALB`, `TPE1`/`TPE2`, `TCON`, `TLAN`, embedded cover), and skips already downloaded files

---

## Features

- **Programs, Collections & Single Episodes:** Works with `/sendung/...`, `/sammlung/...`, and `/episode/...` URLs from both `ardaudiothek.de` and `ardsounds.de`.
- **Full Series Downloads:** Automatically paginates through all episodes (`pageInfo` / `offset`).
- **Audiobookshelf-Ready (`--audiobookshelf` / `-a`):**
  - Organizes downloads into `<target>/<Program>/<Episode>/<Episode>.mp3`
  - Downloads the 1:1 show cover as `cover.jpg` into both program and episode folders
  - Writes UTF-8 ID3v2.3 tags and embeds the cover art
  - Atomic writes (`.tmp` → `.mp3`) and automatic resume/skip for existing files (> 1 MB)

---

## Installation

### Prerequisites
- **Go 1.22+** (to build the binary), **or**
- **Docker**

### Build Binary
```sh
git clone https://github.com/Snikeman-hub/audiotheker.git
cd audiotheker
git checkout feat/audiobookshelf-mode
make bin
```

### Build Docker Image
```sh
git clone https://github.com/Snikeman-hub/audiotheker.git
cd audiotheker
git checkout feat/audiobookshelf-mode
docker build -f Dockerfile.amd64 -t audiotheker:abs .
```

---

## Usage

### Standard Mode (flat folder)
```sh
./build/audiotheker download \
  "https://www.ardsounds.de/sendung/urn:ard:show:8103e24c954e0404/" \
  /path/to/downloads
```

### Audiobookshelf Mode (recommended for Hörspiele / Audiobooks)
```sh
# Binary
./build/audiotheker download --audiobookshelf --author "Michael Koser" \
  "https://www.ardsounds.de/sendung/urn:ard:show:8103e24c954e0404/" \
  /path/to/audiobooks

# Docker
docker run --rm --user $(id -u):$(id -g) \
  -v /path/to/audiobooks:/download \
  audiotheker:abs download --audiobookshelf \
  "https://www.ardsounds.de/sendung/urn:ard:show:8103e24c954e0404/" \
  /download
```

### Flags
| Flag | Short | Description |
| --- | --- | --- |
| `--audiobookshelf` | `-a` | Organize into `<Program>/<Episode>/` folders with `cover.jpg` and ID3v2.3 tags |
| `--author <name>` | | Override ID3 artist/author tag (`TPE1`/`TPE2`) in Audiobookshelf mode |

---

## License

Distributed under the Apache-2.0 License. See `LICENSE` for more information.
Original project by [fbngrmr/audiotheker](https://github.com/fbngrmr/audiotheker).
