"""Local Linux build of the exact forward slice; no deployment operations."""
from pathlib import Path
import hashlib
import io
import json
import os
import subprocess
import tarfile

root = Path('C:/Users/Samuel/Documents/Projects/Hermes/werbert/temp_doc/blueprint-recovery-20261210')
forward = root / 'native-inclusion-forward'
source = forward / 'engine'
assert source.is_dir()
sha = lambda p: hashlib.sha256(p.read_bytes()).hexdigest()
inventory = lambda folder: {p.relative_to(folder).as_posix(): sha(p) for p in sorted(folder.rglob('*')) if p.is_file()}
files = inventory(source)
base = root / 'deployed-klm-candidate'
base_files = inventory(base)
assert files['runner_inputs.go'] == json.loads((forward / 'source-delta.json').read_text())['changed_files']['runner_inputs.go']['after']
binary = forward / 'klm-linux-amd64'
assert not binary.exists(), 'Preserve an existing forward binary.'
command = ['go', 'build', '-trimpath', '-buildvcs=false', '-ldflags',
           '-X main.engineVersion=0.6.2-recovery-native-input', '-o', str(binary), '.']
env = {**os.environ, 'GOOS': 'linux', 'GOARCH': 'amd64', 'CGO_ENABLED': '0',
       'GOPROXY': 'off', 'GOSUMDB': 'off', 'GOTOOLCHAIN': 'local', 'GOFLAGS': '-mod=readonly'}
result = subprocess.run(command, cwd=source, env=env, stdout=subprocess.PIPE, stderr=subprocess.STDOUT)
(forward / 'build.log').write_bytes(result.stdout)
print(result.stdout.decode(errors='replace'))
assert result.returncode == 0, 'Linux build failed; inspect build.log.'
assert files == inventory(source), 'Forward source changed during build.'
assert base_files == inventory(base), 'Original candidate changed during build.'
archive = forward / 'source.tgz'
with tarfile.open(archive, 'w:gz') as tf:
    for name in sorted(files):
        data = (source / name).read_bytes()
        info = tarfile.TarInfo('engine/' + name)
        info.size, info.mode = len(data), 0o644
        tf.addfile(info, io.BytesIO(data))
(forward / 'source-manifest.json').write_text(json.dumps(files, indent=2) + '\n')
manifest = {'command': command, 'exit_code': result.returncode,
            'original_candidate_unchanged': True,
            'base_binary_sha256': sha(base / 'artifacts/klm-linux-amd64'),
            'files': {name: sha(forward / name) for name in
                      ('klm-linux-amd64', 'source.tgz', 'source-delta.json', 'source-manifest.json', 'build.log')}}
(forward / 'build-manifest.json').write_text(json.dumps(manifest, indent=2) + '\n')
print(json.dumps(manifest, indent=2))
