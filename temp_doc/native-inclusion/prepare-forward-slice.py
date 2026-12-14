"""Assemble only the native-input delta over the untouched deployed candidate."""
from pathlib import Path
import hashlib
import json
import shutil

repo = Path(__file__).resolve().parents[2]
evidence = Path('C:/Users/Samuel/Documents/Projects/Hermes/werbert/temp_doc/blueprint-recovery-20261210')
base = evidence / 'deployed-klm-candidate' / 'engine'
forward = evidence / 'native-inclusion-forward'
assert base.is_dir() and not forward.exists(), 'Forward slice must be new; original candidate must exist.'
sha = lambda b: hashlib.sha256(b).hexdigest()
original = {p.relative_to(base).as_posix(): sha(p.read_bytes()) for p in base.rglob('*') if p.is_file()}
shutil.copytree(base, forward / 'engine')
changes = {}
for name in ('runner_inputs.go', 'runner_native_input_test.go'):
    target = forward / 'engine' / name
    before = target.read_bytes() if target.exists() else None
    after = (repo / 'engine' / name).read_bytes()
    target.write_bytes(after)
    changes[name] = {'before': sha(before) if before is not None else None, 'after': sha(after)}
for name, old, new in (
    ('pi_interactive.go', 'p.runnerNativeInput(contentText(message["content"]), false)', 'p.runnerNativeInput(message["content"], false)'),
    ('codex_interactive.go', 'c.p.runnerNativeInput(contentText(item["content"]), false)', 'c.p.runnerNativeInput(item["content"], false)'),
):
    target = forward / 'engine' / name
    before = target.read_bytes()
    assert before.count(old.encode()) == 1, 'Unexpected deployed native-input callsite: ' + name
    after = before.replace(old.encode(), new.encode())
    target.write_bytes(after)
    changes[name] = {'before': sha(before), 'after': sha(after)}
assert original == {p.relative_to(base).as_posix(): sha(p.read_bytes()) for p in base.rglob('*') if p.is_file()}
current = {p.relative_to(forward / 'engine').as_posix(): sha(p.read_bytes()) for p in (forward / 'engine').rglob('*') if p.is_file()}
assert set(name for name in current if current[name] != original.get(name)) == set(changes)
manifest = {'base': str(base), 'forward': str(forward), 'base_unchanged': True, 'changed_files': changes}
(forward / 'source-delta.json').write_text(json.dumps(manifest, indent=2) + '\n')
print(json.dumps(manifest, indent=2))
