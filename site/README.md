# inform marketing site

Static product homepage.

```bash
# from repo root (use an absolute path if your cwd is site/)
python3 -m http.server 8765 --bind 127.0.0.1 --directory "$(pwd)/site"
# open http://127.0.0.1:8765/
```

Port 8080 is often taken on this machine (OrbStack). Prefer 8765.

The hero console is set from a real `inform local` run on an Apple M3 Pro (18 GB unified, context 16384, 8.02 ms). The lockfile excerpt is `examples/sovereign-regulated/plan.lock.json`.
