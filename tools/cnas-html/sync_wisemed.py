#!/usr/bin/env python3
import argparse,shutil,hashlib,json
from pathlib import Path
root=Path(__file__).resolve().parents[2];ap=argparse.ArgumentParser();ap.add_argument('--wisemed',required=True);a=ap.parse_args();target=Path(a.wisemed)/'libs/cnas/reports';target.mkdir(parents=True,exist_ok=True);manifest={}
for name in ['reports.json','fonts.json','font-metrics.js','formulas.js','renderer.js']:
 p=root/'readersv3/modules/siui/assets/reports'/name;shutil.copyfile(p,target/name);manifest[name]=hashlib.sha256(p.read_bytes()).hexdigest()
(target/'manifest.json').write_text(json.dumps(manifest,indent=2));print(target)
