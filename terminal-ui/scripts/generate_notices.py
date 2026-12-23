"""Collect notices for the pinned Go dependency graph into the private handover."""
from pathlib import Path
import json,subprocess
raw=subprocess.check_output(['go','list','-m','-json','all'],text=True);dec=json.JSONDecoder();modules=[]
while raw.strip():
 raw=raw.lstrip();obj,n=dec.raw_decode(raw);raw=raw[n:];modules.append(obj)
out=['MIDNIGHT ROYALE / THIRD-PARTY NOTICES\n','Supplied character artwork remains subject to its separate owner permissions.\n'];missing=[]
for m in modules:
 if m.get('Main'):continue
 d=Path(m.get('Dir',''));files=[]
 if d.is_dir():files=[p for p in d.iterdir() if p.is_file() and (p.name.upper().startswith('LICENSE') or p.name.upper().startswith('COPYING') or p.name.upper()=='NOTICE')]
 out.append('\n'+'='*72+'\n'+m['Path']+' '+m.get('Version','')+'\n')
 if not files:missing.append(m['Path']);out.append('See upstream repository for licensing.\n')
 for p in sorted(files):out.append('\n'+p.name+'\n'+p.read_text(errors='replace')+'\n')
goroot=Path(subprocess.check_output(['go','env','GOROOT'],text=True).strip());out.append('\nGo toolchain / standard library\n'+(goroot/'LICENSE').read_text())
Path('THIRD-PARTY-NOTICES.txt').write_text(''.join(out));print(json.dumps({'dependency_modules':len(modules)-1,'missing_notices':missing}))
if missing:raise SystemExit(1)
