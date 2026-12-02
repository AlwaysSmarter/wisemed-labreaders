import json,re,collections,pathlib
out=pathlib.Path(__file__).parent
d=json.load(open('/tmp/cnas_all.json'))
inp=json.load(open('/tmp/wisemed_input.json'))
active=lambda x:x.get('validFrom','')<='2026-10-01'<=x.get('validTo','9999')
services={x['code']:x for x in d['ClinicService'] if active(x)}
labs={x['code']:x for x in d['LaboratoriesService'] if active(x)}
packs={x['service']:x for x in d['ClinSrvMedPack'] if active(x) and x['medSrvPack']=='BAZA'}
groups=collections.defaultdict(set)
for x in d['ClinSrvGrpSpecialty']:
 if active(x):groups[x['specialty']].add(x['serviceGroup'])
spec_alias={'OBSTETRICA-GINECOLOGIE':'OBSTETRICA-GINECOL.','ORL':'OTORINOLARINGOLOGIE','DERMATOLOGIE':'DERMATOVENEROLOGIE','DIABET SI BOLI DE NUTRITIE':'DIABET ZAHARAT'}
mapping={57:'5.05',58:'4.32',62:'4.58',63:'4.15',64:'4.15',67:'5.05',68:'5.05',96:'4.13',97:'5.03',98:'4.09',99:'2.06',101:'4.10',107:'2.02',111:'2.07',112:'2.07',113:'2.07',114:'2.07',127:'1.18',142:'3.07',143:'3.07',144:'3.07',145:'3.07',146:'3.06',147:'3.06',157:'1.16',158:'2.08',159:'2.09',160:'1.05',166:'1.05',167:'1.16',168:'1.18',170:'1.21',180:'1.07',183:'1.16',184:'2.08',185:'2.09',186:'2.09',187:'1.05'}
consult=[91,92,103,104,105,110,115,116,119,120,123,125,132,133,152,153,164,165,177,179,191,192,202,203]
for r in consult:mapping[r]='1G' if r in [132,133] else '1C'
labmap={90:'R_169',149:'R_029',163:'R_040',189:'R_029',200:'R_036'}
reasons={
43:'Labioplastia nu are echivalent clinic distinct identificat.',44:'Alcoolizarea chistului endometriozic nu are echivalent clinic distinct identificat.',45:'Intervenție pentru incontinență cu bandeletă, fără echivalent clinic distinct identificat.',46:'Cerclajul nu are echivalent clinic distinct identificat.',
47:'Test ALICE fără echivalent identificat.',48:'Test ERA fără echivalent identificat.',49:'Test EMMA fără echivalent identificat.',50:'Histeroscopie cu miomectomie/rezecție sept, fără cod clinic echivalent identificat.',51:'Pachet histeroscopie cu proceduri multiple. Nu poate fi redus la extracție DIU 4.58 sau polip 5.05.',52:'Histeroscopie diagnostică fără cod clinic echivalent identificat.',53:'Anestezia locală prin infiltrație nu identifică sigur infiltrația nervoasă regională 7.07.',54:'Anestezie IV fără cod clinic distinct identificat.',55:'Amniocenteză fără cod clinic distinct identificat.',56:'Conizație/amputație cu anestezie. Candidat ZI.12 numai pentru tratamentul leziunilor precanceroase și pachetul complet; tarif în lei, nu puncte.',59:'Pansamentul de col nu identifică sigur tratamentul postoperator 4.34.',60:'Puncție de chist/tumoră nespecificată; fără echivalent unic identificat.',61:'Puncție de chist/tumoră nespecificată; fără echivalent unic identificat.',65:'Electrorezecție de col. De diferențiat 5.06/5.07 de ZI.12, după procedură și indicație.',66:'Biopsie testiculară TESE fără echivalent clinic distinct identificat.',69:'Biopsie col: de diferențiat recoltarea 1.20 de pachetul de diagnostic precoce ZI.11.',70:'Biopsie col/vulvă: sediul și conținutul nu permit alegerea unui singur cod.',71:'Denumire alternativă col/vegetații: posibile 5.06, 5.07, 5.05 sau 5.08; necesită separare.',72:'Colposcopie/vulvoscopie în aceeași denumire; 3.08 corespunde doar colposcopiei.',73:'Chiuretaj biopsic fără cod clinic echivalent identificat.',74:'Chiuretaj aspirativ fără cod clinic echivalent identificat.',75:'Histerosonografie cu contrast fără echivalent sigur identificat.',76:'Candidat 8.02 doar dacă instilația este terapeutică; denumirea nu exclude scopul diagnostic.',77:'Test non-stres fetal fără cod clinic distinct identificat.',85:'Ecografie + dublu test: trebuie clarificat dacă include markerii biochimici și TN; nu echivalez automat cu R_038.',90:'Codul ecografiei transvaginale de bază; fără punctaj în LabSrvMedPack, fără spor pentru 3D.',95:'Sutură plagă ORL: de diferențiat 4.12 (traumatisme ORL) și 4.32 (tratamentul plăgilor).',100:'Candidat 6.02 pentru toaleta auriculară unilaterală (2 proceduri); „tratament local” nu este suficient pentru echivalare.',102:'Pachet audiogramă + timpanogramă. 2.05 acoperă audiograma, nu identifică întregul pachet.',106:'Exoftalmometrie fără cod distinct identificat; nu echivalez cu biometrie.',108:'Test Schirmer fără cod distinct identificat.',109:'Retinofotografie fără cod distinct identificat; nu echivalez cu OCT 3.71 sau oftalmoscopie 1.01.',128:'MMSE fără cod clinic distinct identificat; nu echivalez automat cu evaluare psihologică.',129:'Candidat 1.17 numai pentru măsurarea forței musculare cu dinamometrul; metoda nu este precizată.',134:'Serviciu de spitalizare de zi nespecificat; lipsesc procedura/cazul și diagnosticul pentru cod SPT.',136:'Anestezie pentru endoscopii fără cod clinic distinct identificat.',137:'Anestezie pentru endoscopie fără cod clinic distinct identificat.',138:'Test rapid HP: proba și metoda lipsesc; nu echivalez automat cu antigenul H. pylori.',139:'Histopatologie: numărul blocurilor și colorațiile lipsesc; „o piesă” nu determină codul.',140:'Prelevarea biopsiei digestive poate fi inclusă în 3.06/3.07; 1.20 nu este în grupa gastroenterologie.',141:'Videocapsula nu este echivalentă automat cu endoscopia digestivă inferioară 3.07.',148:'Ecografie cu contrast: fără cod echivalent sigur; nu reduc la ecografia abdominală nativă.',171:'Inițiere kit CGM fără cod clinic distinct identificat.',172:'Montare senzor cu dispozitiv inclus, fără cod clinic distinct identificat.',173:'Montare senzor cu dispozitiv inclus, fără cod clinic distinct identificat.',174:'Bioimpedanță pentru compoziție corporală; nu este bioimpedanță toracică hemodinamică 3.09.',178:'Plan nutrițional personalizat nu este echivalent sigur cu educația terapeutică și nutrițională 6.04.',181:'Pulsoximetrie fără cod clinic distinct identificat.',193:'Consiliere nutrițională copii, 6 ședințe, fără cod clinic echivalent identificat pentru endocrinologie.',194:'Consiliere nutrițională adulți, 6 ședințe, fără cod clinic echivalent identificat pentru endocrinologie.',195:'Plan alimentar fără cod clinic distinct identificat pentru endocrinologie.',197:'Bioimpedanță corporală; nu este monitorizarea hemodinamică 3.09.',198:'Candidat 2.13 pentru ultrasunete; dacă este DXA, candidatul este R_027. Tehnica nu este precizată.'}
combined=[80,81,82,83,84,86,87,88,89,124,130,150,161,162,188,199]
for r in combined:reasons[r]='Pachet cu mai multe componente (consultație, investigație și/sau proceduri); nu există un singur cod echivalent. Necesită separarea serviciilor.'
records=[]
for row,vals in enumerate(inp['rows'][1:],2):
 full=vals[1]; name,spec=full.rsplit('(Root>',1);spec=spec.rstrip(')');canonical=spec_alias.get(spec,spec)
 code=mapping.get(row) or labmap.get(row)
 rec={'row':row,'name':name,'specialty':spec,'code':code,'points':None,'cnas_name':'','status':'Nemap at'.replace(' ',''),'reason':''}
 if row in mapping:
  srv=services[code]; assert not srv.get('serviceGroup') or srv['serviceGroup'] in groups[canonical], (row,code,canonical,srv.get('serviceGroup'))
  pack=packs[code]; key='pointsSrg' if row in consult and spec in ['ORL','OFTALMOLOGIE','OBSTETRICA-GINECOLOGIE','UROLOGIE'] else 'points'
  rec.update(points=float(pack[key]),cnas_name=srv['name'],status='Mapat',reason=f'Pachet BAZA, câmp {key}.')
  if row in consult:rec['reason']+=' Consultație/control ≥4 ani, conform confirmării.'
  if row in [57,63,67,68]:rec['reason']+=' Cod pentru procedura principală; anestezia nu primește puncte suplimentare.'
  if row in [111,112,113,114]:rec['reason']+=' Punctajul unui serviciu; nu multiplicat cu numărul leziunilor.'
  if row==185:rec['reason']+=' Un serviciu; nu dublez punctajul pentru 48 h.'
  if row in [143,145,147,165]:rec['reason']+=' Corespondență de nomenclator; mențiunea fără bilet nu confirmă condițiile de decontare.'
 elif row in labmap:
  rec.update(cnas_name=labs[code]['name'],status='Cod fără punctaj',reason=reasons.get(row,'Investigație paraclinică prezentă în nomenclatorul CLIN, inClinic=true; LabSrvMedPack nu definește punctaj.'))
 else:
  if row<=42:reason='Serviciu/pachet FIV fără echivalent unic identificat în nomenclatorul clinic cu punctaj.'
  elif row in reasons:reason=reasons[row]
  elif any(t in name.lower() for t in ['referat','adeverinta','document medical']):reason='Document administrativ fără cod clinic distinct identificat.'
  elif 'interpretare' in name.lower():reason='Interpretarea rezultatelor/analizelor nu are cod clinic distinct identificat; nu echivalez automat cu o consultație completă.'
  elif 'taxa' in name.lower():reason='Taxă fără cod clinic de serviciu identificat.'
  else:raise Exception((row,name))
  rec['reason']=reason
 records.append(rec)
json.dump(records,open(out/'mapping.json','w'),ensure_ascii=False,indent=2)
counts=collections.Counter(x['status'] for x in records)
print(dict(counts));print([(x['row'],x['name'],x['code'],x['points']) for x in records if x['code']])
lines=['Rezumat mapare CNAS – Preturi WiseMED','',f'202 servicii analizate. {counts["Mapat"]} cu cod și punctaj, {counts["Cod fără punctaj"]} numai cu cod, {counts["Nemapat"]} nemapate.','Sursă: NomenclatoareClinice_20261001.xml; valabilitate la 01.10.2026.','Doar foaia Preturi WiseMED, coloanele C, D, R, U și Z sunt modificate.','C = CAS. D și R sunt goale pe toate rândurile. U și Z sunt goale când nu există mapare.','Denumirile sunt în B, nu în A. Consultațiile/controlul folosesc codul pentru ≥4 ani, conform confirmării.','Consultații chirurgicale OG/ORL/oftalmologie/urologie: pointsSrg; celelalte consultații și procedurile: points.','Punctajele sunt pe serviciu, fără majorări și fără multiplicare după durata, leziunile ori componentele din numele comercial.','Codurile de investigații paraclinice sunt identificate în același nomenclator CLIN, dar nu au punctaj definit.','Corespondența de denumire/specialitate nu verifică personalizarea contractului ori eligibilitatea unui caz.','','REZUMAT PE SPECIALITĂȚI']
for spec in dict.fromkeys(x['specialty'] for x in records):
 sub=[x for x in records if x['specialty']==spec];c=collections.Counter(x['status'] for x in sub)
 lines.append(f'{spec}: {len(sub)} total; {c["Mapat"]} cod + punctaj; {c["Cod fără punctaj"]} cod fără punctaj; {c["Nemapat"]} nemapate.')
lines+=['','SERVICII NEMAPATE SAU FĂRĂ PUNCTAJ']
for x in records:
 if x['status']!='Mapat':lines.extend([f'Rând {x["row"]} | {x["specialty"]} | {x["name"]}',f'  {x["status"]}. '+(f'Cod completat: {x["code"]}. ' if x['code'] else '')+x['reason']])
lines+=['','CORESPONDENȚE COMPLETATE']
for x in records:
 if x['status']=='Mapat':lines.extend([f'Rând {x["row"]} | {x["specialty"]} | {x["name"]}',f'  {x["code"]} | {x["points"]:g} puncte | {x["cnas_name"]}',f'  {x["reason"]}'])
(out/'Rezumat_mapare_CNAS.txt').write_text('\n'.join(lines),encoding='utf8')
