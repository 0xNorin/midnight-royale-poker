"""Regenerate square face thumbnails (28x14 terminal cells, 28x28 RGB samples,
Lanczos half-block) from the prepared per-character *_face.png sources in each
collection folder. The *_face.png files are square and already framed; this
script only downscales to 28x28 samples and emits the half-block ANSI stream.

Run from terminal-ui:
  ../image-tools/.venv/bin/python scripts/make_faces_all.py

An external collection (sources outside the repo, e.g. a prepared collection
not yet committed to players/final-artwork) can be supplied at run time. Its
manifest entries record a logical source reference (never a user-specific
absolute path):

  ../image-tools/.venv/bin/python scripts/make_faces_all.py \
      --external starlight-lodge /path/to/faces
"""
from pathlib import Path
import argparse
import json
import hashlib
import re
import unicodedata

from PIL import Image

COLLECTIONS = ['grand-riviera-hotel', 'azure-palms-resort']
CELL_W, CELL_H = 28, 14  # terminal cells (half-block => 28x28 RGB samples)

_SLUG_RE = re.compile(r'[a-z0-9]+(?:-[a-z0-9]+)*')


def encode_halfblock(im):
    lines = []
    for y in range(0, im.height, 2):
        row = ''
        for x in range(im.width):
            a = im.getpixel((x, y))
            b = im.getpixel((x, y + 1))
            row += '\x1b[38;2;%d;%d;%dm\x1b[48;2;%d;%d;%dm\u2580' % (*a, *b)
        lines.append(row + '\x1b[0m\n')
    return ''.join(lines)


def is_ascii_slug(value):
    """True for a nonempty lowercase ASCII slug (letters/digits/hyphens)."""
    return bool(_SLUG_RE.fullmatch(value))


def ascii_machine_id(name):
    """Fold a source name to a lowercase ASCII stable machine ID via Unicode
    normalization plus ASCII folding (lucia stays lucia, lucía becomes lucia)."""
    normalized = unicodedata.normalize('NFKD', name)
    return normalized.encode('ascii', 'ignore').decode('ascii').lower()


def preflight(collections):
    """Validate every configured collection and source before any output.

    Returns a flat list of (collection_id, source_path, machine_id, external).
    Raises ValueError naming the collection and source on the first failure;
    this function writes nothing.
    """
    seen = {}
    entries = []
    for coll_id, source_dir, external in collections:
        if not is_ascii_slug(coll_id):
            raise ValueError(
                f"Invalid collection ID {coll_id!r}: expected a lowercase ASCII slug"
            )
        source_dir = Path(source_dir)
        if not source_dir.is_dir():
            raise ValueError(
                f"Collection {coll_id!r}: source directory does not exist or is not a directory: {source_dir}"
            )
        sources = sorted(source_dir.glob('*_face.png'))
        if not sources:
            raise ValueError(
                f"Collection {coll_id!r}: no *_face.png sources found in {source_dir}"
            )
        for src in sources:
            machine_id = ascii_machine_id(src.name[:-len('_face.png')])
            if not is_ascii_slug(machine_id):
                raise ValueError(
                    f"Collection {coll_id!r}: invalid machine ID {machine_id!r} derived from {src.name}"
                )
            with Image.open(src) as opened:
                if opened.format != 'PNG':
                    raise ValueError(
                        f"Collection {coll_id!r}: {src.name} is not a genuine PNG (detected {opened.format})"
                    )
                if opened.mode != 'RGB':
                    raise ValueError(
                        f"Collection {coll_id!r}: {src.name} is not RGB mode (detected {opened.mode})"
                    )
                if opened.size != (456, 456):
                    raise ValueError(
                        f"Collection {coll_id!r}: {src.name} is not 456x456 (detected {opened.size[0]}x{opened.size[1]})"
                    )
            display = f"{coll_id}/{src.name}"
            previous = seen.get(machine_id)
            if previous is not None:
                raise ValueError(
                    f"Duplicate machine ID {machine_id!r}: {previous} and {display} both normalize to it"
                )
            seen[machine_id] = display
            entries.append((coll_id, src, machine_id, external))
    return entries


def build_faces(collections, out_dir):
    """Generate face artifacts for each validated collection.

    Runs a full preflight first so a validation failure writes nothing (no face
    artifacts, no partial manifest, existing outputs untouched). Returns the
    manifest entries in collection order. External collections record a logical
    'collection/source-filename' reference instead of a filesystem path.
    """
    entries = preflight(collections)

    out_dir.mkdir(parents=True, exist_ok=True)
    manifest = []
    for coll_id, src, machine_id, external in entries:
        source = Image.open(src).convert('RGB')
        im = source.resize((CELL_W, CELL_H * 2), Image.Resampling.LANCZOS)
        (out_dir / ('%s.ans' % machine_id)).write_text(encode_halfblock(im), encoding='utf-8', newline='\n')
        im.save(out_dir / ('%s.png' % machine_id))
        # keep the prepared square source as the provenance crop
        source.save(out_dir / ('%s.crop.png' % machine_id))
        logical_source = '%s/%s' % (coll_id, src.name) if external else str(src)
        manifest.append({
            'name': machine_id,
            'collection': coll_id,
            'source': logical_source,
            'source_sha256': hashlib.sha256(src.read_bytes()).hexdigest(),
            'source_dimensions': {'width': source.width, 'height': source.height},
            'samples': [CELL_W, CELL_H * 2],
            'terminal_cells': [CELL_W, CELL_H],
            'sample_rgb_sha256': hashlib.sha256(im.tobytes()).hexdigest(),
        })
    (out_dir / 'manifest.json').write_text(json.dumps(manifest, indent=2) + '\n')
    return manifest


def main(argv=None):
    parser = argparse.ArgumentParser(
        description='Regenerate selector face thumbnails from *_face.png sources.')
    parser.add_argument(
        '--external', nargs=2, metavar=('COLLECTION', 'SOURCE_DIR'),
        action='append', default=[],
        help='Optional external collection: --external <collection-id> <source-dir>. '
             'The manifest records a logical source reference (not an absolute path).')
    args = parser.parse_args(argv)

    collections = []
    for coll in COLLECTIONS:
        collections.append((coll, Path('../players/final-artwork') / coll, False))
    for coll_id, source_dir in args.external:
        collections.append((coll_id, Path(source_dir), True))

    manifest = build_faces(collections, Path('../players/terminal-artwork/faces'))
    print('Generated %d face thumbnails (%dx%d cells) from prepared *_face.png sources.'
          % (len(manifest), CELL_W, CELL_H))


if __name__ == '__main__':
    main()
