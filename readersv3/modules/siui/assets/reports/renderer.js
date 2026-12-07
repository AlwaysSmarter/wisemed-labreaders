/* CNAS RPT migration: native HTML/CSS, no Crystal, Java, external scripts, fonts or images.
 * Layout units remain source twips (1/1440 inch). Data keys retain source table.field names. */
(function(root){'use strict';
const F=root.CnasFormula,pt=v=>(Number(v)||0)/20,csspt=v=>pt(v)+'pt',own=(o,k)=>Object.prototype.hasOwnProperty.call(o,k),text=v=>v==null?'':String(v);
const align={Left:'left',Right:'right',HorizontalCenter:'center',Center:'center',Justified:'justify'},line={Single:'solid',Dash:'dashed',Dot:'dotted',Double:'double'},color=v=>v==null||v<0?'transparent':'#'+Number(v).toString(16).padStart(6,'0');
function el(tag,cls){const n=document.createElement(tag);if(cls)n.className=cls;return n;}
function flatten(data){const out=Object.create(null);for(const [k,v]of Object.entries(data||{})){if(v&&typeof v==='object'&&!Array.isArray(v)&&!(v instanceof Date)){for(const [f,x]of Object.entries(v))out[(k+'.'+f).toLowerCase()]=x;}else out[k.toLowerCase()]=v;}return out;}
function context(report,data,options,index=1){
 const vals=flatten(data),types=Object.fromEntries(Object.entries(report.fields||{}).map(([k,v])=>[k.toLowerCase(),v])),forms=Object.fromEntries(Object.entries(report.formulas||{}).map(([k,v])=>[k.toLowerCase(),v])),memo={},active=new Set();
 const env={recordNumber:index,pageNumber:1,pageCount:1,current:null,defaultValue:null,field(name){
  if(options.blank)return null;
  if(name.startsWith('@')){const k=name.slice(1).toLowerCase();if(own(memo,k))return memo[k];if(active.has(k))throw Error('Cyclic formula '+name);if(!own(forms,k))throw Error('Unknown source formula '+name);active.add(k);const v=F.evaluate(forms[k].text,env);active.delete(k);return memo[k]=v;}
  const k=name.toLowerCase();if(!own(vals,k)){options.missing.add(name);return null;}
  const v=vals[k];if(v==null||v==='')return v===''?'':null;
  const type=types[k];if(type==='xsd:dateTime'||type==='xsd:date'){const d=new Date(v);if(!Number.isFinite(d.getTime()))throw Error('Invalid date '+name);return d;}
  if(type==='xsd:boolean'){if(![true,false,0,1,'0','1'].includes(v))throw Error('Invalid boolean '+name);return v===true||v===1||v==='1';}
  if(['xsd:long','xsd:decimal','xsd:double','xsd:int'].includes(type)){if(!Number.isFinite(Number(v)))throw Error('Invalid number '+name);return Number(v);}return v;
 }};return env;
}
function value(source,env){if(!source)return '';return F.evaluate(source,env);}
function condition(obj,id,env,fallback){const f=(obj?.ConditionFormulas||[]).find(x=>x.ID===id);if(!f)return fallback;const prev=env.defaultValue;env.defaultValue=fallback;try{return F.evaluate(f.Value.Text,env)??fallback;}finally{env.defaultValue=prev;}}
function leading(f){return root.CnasFontMetrics?.[f.Name+'|'+(f.Bold?'700':'400')+'|'+(f.Italic?'italic':'normal')]||1.15;}
function font(node,fc,env){if(!fc||!fc.Font)return;const f=fc.Font;node.style.fontFamily='"'+f.Name.replace(/["\\]/g,'')+'"';node.style.fontSize=condition(fc,'Size',env,(f['Size.Low']||100000)/10000)+'pt';node.style.fontWeight=f.Bold?'700':String(f.Weight||400);node.style.fontStyle=f.Italic?'italic':'normal';node.style.textDecoration=[f.Underline?'underline':'',f.Strikethrough?'line-through':''].filter(Boolean).join(' ');node.style.color=color(fc.Color);if(node.classList.contains('rpt-object'))node.style.lineHeight=String(leading(f));}
function displayed(v,fmt){
 if(v==null)return '';
 if(v instanceof Date){const df=fmt?.DateFormat,d=F.format(v,df?.DateOrder==='DayMonthYear'?'dd/MM/yyyy':'M/d/yy');if(fmt?.DateTimeFormat){const h=v.getUTCHours();return d+(fmt.DateTimeFormat.DateTimeSeparator||'  ')+(h%12||12)+':'+String(v.getUTCMinutes()).padStart(2,'0')+' '+(h<12?'AM':'PM');}return d;}
 if(typeof v==='number'){const f=fmt?.NumericFormat;if(f){if(f.SuppressIfZero&&v===0)return f.ZeroValueString||'';return v.toLocaleString('en-US',{minimumFractionDigits:f.NDecimalPlaces||0,maximumFractionDigits:f.NDecimalPlaces||0,useGrouping:!!f.ThousandsSeparator});}return String(v);}
 if(typeof v==='boolean')return v?'True':'False';return String(v);
}
function border(node,b,env,thickness=20){if(!b)return;for(const side of ['Left','Right','Top','Bottom']){const style=condition(b,side+'LineStyle',env,b[side+'LineStyle']);if(line[style])node.style['border'+side]=csspt(thickness)+' '+line[style]+' '+color(b.BorderColor);}if(b.BackColor>=0)node.style.backgroundColor=color(b.BackColor);}
function para(p,env){const n=el('div','rpt-paragraph');n.style.textAlign=align[p.Alignment]||'left';const spacing=p.IndentAndSpacingFormat||{};n.style.paddingLeft=csspt(spacing.LeftIndent);n.style.paddingRight=csspt(spacing.RightIndent);n.style.textIndent=csspt(spacing.FirstLineIndent);n.style.lineHeight=spacing.LineSpacingType==='Exact'?csspt(spacing.LineSpacing):((spacing.LineSpacing||1)*Math.max(...(p.Elements||[]).map(e=>{const f=e.FontColor?.Font;return f?(f['Size.Low']/10000)*leading(f):0;}),1))+'pt';
 for(const e of p.Elements||[]){const s=el('span');font(s,e.FontColor,env);s.style.letterSpacing=csspt(e.CharacterSpacing);s.textContent=e.Kind==='Field'?displayed(value(e.DataSource,env),e.FieldFormat):text(e.Text);n.append(s);}if(!n.textContent)n.append(document.createTextNode('\u00a0'));return n;}
function object(o,env,report,data,options){
 if(condition(o.ObjectFormat,'Suppress',env,o.ObjectFormat?.Suppress))return null;
 const n=el('div','rpt-object rpt-'+o.Kind.toLowerCase());n.dataset.object=o.ObjectName;Object.assign(n.style,{left:csspt(o.Left),top:csspt(o.Top),width:csspt(o.Width),height:csspt(o.Height)});font(n,o.FontColor,env);
 const rot=o.ObjectFormat?.TextRotationAngle;if(rot==='Rotate90'){n.style.width=csspt(o.Height);n.style.height=csspt(o.Width);n.style.top=csspt(o.Top+o.Height);n.style.transform='rotate(-90deg)';n.style.transformOrigin='top left';}else if(rot&&rot!=='Rotate0')throw Error('Unsupported source text rotation '+rot);
 if(o.Kind==='Line'||o.Kind==='Box'){
  const svg=document.createElementNS('http://www.w3.org/2000/svg','svg');const w=Math.max(pt(o.Width),1),h=Math.max(pt(o.Height),1);svg.setAttribute('width',w+'pt');svg.setAttribute('height',h+'pt');svg.setAttribute('viewBox',`0 0 ${w} ${h}`);svg.style.overflow='visible';svg.style.display='block';n.style.lineHeight='0';
  const shape=document.createElementNS(svg.namespaceURI,o.Kind==='Line'?'line':'rect');if(o.Kind==='Line'){shape.setAttribute('x1','0');shape.setAttribute('y1','0');shape.setAttribute('x2',o.Width===0?'0':String(w));shape.setAttribute('y2',o.Height===0?'0':String(h));}else{shape.setAttribute('width',w);shape.setAttribute('height',h);shape.setAttribute('rx',pt(o.CornerEllipseWidth)/2);shape.setAttribute('ry',pt(o.CornerEllipseHeight)/2);}shape.setAttribute('fill',o.Border?.BackColor>=0?color(o.Border.BackColor):'none');shape.setAttribute('stroke',color(o.Border?.BorderColor||0));shape.setAttribute('stroke-width',pt(o.LineThickness||20));const ls=Object.values(o.Border||{}).find(v=>v==='Dot'||v==='Dash');if(ls)shape.setAttribute('stroke-dasharray',ls==='Dot'?'1 2':'4 2');svg.append(shape);n.append(svg);return n;
 }
 if(o.Kind==='Subreport'){
  const sub=report.subreports[o.SubreportName];if(!sub)throw Error('Missing subreport '+o.SubreportName);
  const supplied=options.subreports?.[o.SubreportName]||{},subData={...data,...supplied.data};
  for(const link of o.Links||[])subData['?'+link.LinkedPName]=value(link.MainReportFieldName,env);
  const rows=(supplied.rows||[{}]).filter(row=>!sub.recordFilter||F.evaluate(sub.recordFilter,context(sub,{...subData,...row},options))===true);
  if(!rows.length&&o.SuppressBlankSubreport)return n;
  const box=el('div','rpt-subreport');let y=0;
  for(const entry of sequence(sub,rows,subData)){
   const e=context(sub,{...subData,...entry.row},options,entry.index);const s=section(entry.section,e,sub,{...subData,...entry.row},options);box.append(s);s.style.top=csspt(y);s.style.position='absolute';y+=entry.section.Height;
  }n.append(box);n.style.height=csspt(Math.max(o.Height,y));return n;
 }
 if(o.Kind==='BlobField'){
  const v=value(o.DataSource,env);if(v){if(typeof v!=='string'||!/^data:image\/(png|jpeg);base64,[A-Za-z0-9+/=\r\n]+$/.test(v))throw Error('Images must be embedded PNG/JPEG: '+o.DataSource);const img=el('img');img.src=v;img.style.width='100%';img.style.height='100%';img.style.objectFit=o.PictureFormat?.PreserveAspectRatio?'contain':'fill';n.append(img);}return n;
 }
 if(o.Kind==='Text'||o.Kind==='FieldHeading'){for(const p of o.Paragraphs||[])n.append(para(p,env));}
 else if(o.Kind==='Field'){
  const v=value(o.DataSource,env);env.current=v;const rendered=displayed(v,o.FieldFormat),spacing=o.FieldFormat?.StringFormat?.CharacterSpacing;
  if(spacing>0){for(const char of rendered){const cell=el('span');cell.style.display='inline-block';cell.style.width=csspt(spacing);cell.textContent=char;n.append(cell);}}else n.textContent=rendered;n.style.whiteSpace='pre-wrap';n.style.overflowWrap='anywhere';n.style.textAlign=align[o.ObjectFormat?.HorizontalAlignment]||(typeof v==='number'?'right':'left');
 }else throw Error('Unsupported RPT object '+o.Kind);
 border(n,o.Border,env);env.current=null;
 n.style.overflow=o.ObjectFormat?.CanGrow?'visible':'hidden';
 const staticSingleLine=o.Kind==='Text'&&o.Paragraphs?.length===1&&o.Paragraphs[0].Elements.every(e=>e.Kind==='Text'&&!text(e.Text).includes('\n'))&&(o.Height<=((o.FontColor?.Font?.['Size.Low']||100000)/10000)*32||rot==='Rotate90');
 if(staticSingleLine){n.firstElementChild.style.whiteSpace='pre';n.style.overflow='visible';n.style.clipPath='inset(0 -3pt 0 0)';}
 if(o.ObjectFormat?.CanGrow){n.style.minHeight=n.style.height;n.style.height='auto';n.dataset.grow='1';}return n;
}
function section(s,env,report,data,options){const n=el('div','rpt-section');n.dataset.section=s.Name;n.dataset.sourceHeight=String(s.Height);n.style.width=csspt(s.Width);n.style.height=csspt(s.Height);for(const o of s.Objects){const child=object(o,env,report,data,options);if(child)n.append(child);}return n;}
function sections(report,pair,type){return report.Areas.filter(a=>a.AreaPairType==='crs:'+pair&&a.AreaType==='crs:'+type&&!a.Format?.Suppress&&!a.Format?.Hide).flatMap(a=>a.Sections.map((s,i)=>({...s,Format:{...s.Format,NewPageBefore:!!s.Format?.NewPageBefore||(i===0&&!!a.Format?.NewPageBefore),NewPageAfter:!!s.Format?.NewPageAfter||(i===a.Sections.length-1&&!!a.Format?.NewPageAfter)}}))).filter(s=>!s.Format?.Suppress);}
function sequence(report,rows,data={}){
 const out=[],push=(ss,row={},index=1)=>ss.forEach(section=>out.push({section,row,index}));push(sections(report,'Report','Header'));
 const group=report.groups?.Group,groups=new Map();if(Array.isArray(group))throw Error('Nested groups not present in this source catalog');
 const key=group?.ConditionField?group.ConditionField.TableAlias+'.'+group.ConditionField.Name:null;
 for(const row of rows){const val=key?flatten({...data,...row})[key.toLowerCase()]:'';const k=JSON.stringify(val??null);if(!groups.has(k))groups.set(k,[]);groups.get(k).push(row);}
 let ordered=[...groups.entries()];if(key)ordered.sort((a,b)=>{const x=JSON.parse(a[0]),y=JSON.parse(b[0]);const delta=typeof x==='number'&&typeof y==='number'?x-y:text(x).localeCompare(text(y),'ro',{sensitivity:'base'});return group.Sort?.Direction==='DescendingOrder'?-delta:delta;});let index=1;for(const [,entries] of ordered){push(sections(report,'Group','Header'),entries[0],index);for(const row of entries)push(sections(report,'Details','Details'),row,index++);push(sections(report,'Group','Footer'),entries[entries.length-1],index-1);}
 push(sections(report,'Report','Footer'),rows[rows.length-1]);return out;
}
const style=`*{box-sizing:border-box}html,body{margin:0;padding:0}body{background:#e5e7eb}.rpt-page{position:relative;background:white;margin:12px auto;overflow:hidden;break-after:page;page-break-after:always}.rpt-page:last-child{break-after:auto;page-break-after:auto}.rpt-section{position:relative;flex:none}.rpt-object{position:absolute;font-family:Arial;font-size:10pt;line-height:1.13;font-kerning:none;margin:0;padding:0}.rpt-text,.rpt-fieldheading{white-space:pre-wrap;overflow-wrap:normal}.rpt-paragraph{margin:0;padding:0}.rpt-field{padding:0 1.5pt}.rpt-viewport{position:absolute;overflow:hidden}.rpt-section-copy{position:absolute}.rpt-error{font:16px sans-serif;background:#fee;color:#900;padding:20px}@media print{body{background:white}.rpt-page{margin:0;box-shadow:none}}`;
async function render(report,data={},config={}){
 const target=config.target||document.body,options={...config,missing:new Set()},rows=config.rows||[{}];root.printReady=false;root.printError=null;delete document.documentElement.dataset.reportReady;delete document.documentElement.dataset.reportError;try{if(!Array.isArray(rows)||rows.length>1000)throw Error('rows must be an array of at most 1000 records');
 const pr=report.print,margin=pr.PageMargins,W=pr.PageContentWidth+margin.Left+margin.Right,H=pr.PageContentHeight+margin.Top+margin.Bottom,content=pr.PageContentHeight;
 let sheet=document.getElementById('cnas-rpt-style');if(!sheet){sheet=el('style');sheet.id='cnas-rpt-style';document.head.append(sheet);}sheet.textContent=style+`@page{size:${csspt(W)} ${csspt(H)};margin:0}`;
 target.replaceChildren();const measure=el('div','rpt-measure');Object.assign(measure.style,{position:'absolute',left:'-100000px',top:'0',width:csspt(pr.PageContentWidth),visibility:'hidden'});document.body.append(measure);
 const headers=sections(report,'Page','Header'),footers=sections(report,'Page','Footer'),sum=xs=>xs.reduce((v,s)=>v+s.Height,0),hh=sum(headers),fh=sum(footers),capacity=content-hh-fh;
 if(capacity<=0)throw Error('Source page header/footer consumes page');let page,y=0,pages=[],repeatRow=null;const repeatGroup=report.Areas.some(a=>a.AreaPairType==='crs:Group'&&a.AreaType==='crs:Header'&&a.Format?.RepeatGroupHeader);
 const base=context(report,data,options);
 function put(node,x,top){node.style.position='absolute';node.style.left=csspt(x);node.style.top=csspt(top);page.append(node);}
 function newPage(first=false){page=el('article','rpt-page');page.style.width=csspt(W);page.style.height=csspt(H);page.dataset.page=String(pages.length+1);target.append(page);pages.push(page);base.pageNumber=pages.length;let hy=margin.Top;if(!first)for(const s of headers){put(section(s,base,report,data,options),margin.Left,hy);hy+=s.Height;}y=first?0:hh;if(!first&&repeatGroup&&repeatRow){const e=context(report,repeatRow,options);for(const h of sections(report,'Group','Header')){put(section(h,e,report,repeatRow,options),margin.Left,margin.Top+y);y+=h.Height;}}}
 const reportHeaders=sections(report,'Report','Header');let initialHeader=reportHeaders.some(s=>s.Height>0);
 newPage(initialHeader);
 const items=sequence(report,rows,data);for(const [itemIndex,item] of items.entries()){
  const s=item.section;if(!s.Height&&!s.Objects.length)continue;
  if(initialHeader&&s.AreaPairType!=='crs:Report'||initialHeader&&s.AreaType!=='crs:Header'){
   let hy=margin.Top+y;for(const h of headers){put(section(h,base,report,data,options),margin.Left,hy);hy+=h.Height;}y+=hh;initialHeader=false;
  }
  const merged={...data,...item.row};repeatRow=(s.AreaPairType==='crs:Details'||s.AreaPairType==='crs:Group'&&s.AreaType==='crs:Footer')?merged:null;const env=context(report,merged,options,item.index);env.pageNumber=pages.length;
  const n=section(s,env,report,merged,options);measure.append(n);await document.fonts.ready;
  function measured(sn){let h=Number(sn.dataset.sourceHeight)||0;for(const child of sn.children){if(child.classList.contains('rpt-subreport')){const box=child.firstElementChild;if(box){let y=0;for(const inner of box.children){inner.style.top=csspt(y);y+=measured(inner);}child.style.height=csspt(Math.max(parseFloat(child.style.height)*20||0,y));}}if(child.dataset.grow==='1'||child.classList.contains('rpt-subreport'))h=Math.max(h,parseFloat(child.style.top)*20+child.getBoundingClientRect().height*15);}sn.style.height=csspt(h);return h;}
  let height=measured(n);
  n.style.height=csspt(height);
  if(s.Format?.NewPageBefore&&y>hh)newPage();
  if(s.Format?.KeepTogether&&height>content-fh-y&&y>hh)newPage();
  let offset=0;
  while(offset<height){
   let available=content-fh-y;if(available<=0){newPage();available=capacity;}
   let chunk=Math.min(height-offset,available);
   // Do not bisect glyphs when a large Crystal section spans several pages.
   if(chunk<height-offset){const bounds=n.getBoundingClientRect();const walker=document.createTreeWalker(n,NodeFilter.SHOW_TEXT);let tn;let cut=offset+chunk;
    for(const o of s.Objects){if(o.ObjectFormat?.KeepTogether&&o.Height<=capacity&&o.Top>offset+1&&o.Top<cut&&o.Top+o.Height>cut)cut=Math.min(cut,o.Top);}
    while((tn=walker.nextNode())){if(!tn.textContent.trim())continue;const range=document.createRange();range.selectNodeContents(tn);for(const rect of range.getClientRects()){const top=(rect.top-bounds.top)*15,bottom=(rect.bottom-bounds.top)*15;if(top<cut-.5&&bottom>cut+.5&&top>offset+30)cut=Math.min(cut,top-3);}}chunk=cut-offset;
   }
   if(chunk<=0)throw Error('Cannot paginate '+s.Name);
   const view=el('div','rpt-viewport');Object.assign(view.style,{left:csspt(margin.Left),top:csspt(margin.Top+y),width:csspt(pr.PageContentWidth),height:csspt(chunk)});const copy=n.cloneNode(true);copy.classList.add('rpt-section-copy');copy.style.top=csspt(-offset);view.append(copy);page.append(view);if(s.AreaPairType!=='crs:Report'||s.AreaType!=='crs:Header')page.dataset.hasBody='1';offset+=chunk;y+=chunk;if(offset<height)newPage();
  }
  n.remove();if(s.Format?.NewPageAfter&&items.slice(itemIndex+1).some(next=>next.section.Height||next.section.Objects.length))newPage();
 }
 for(let i=0;i<pages.length;i++){page=pages[i];if(!page.dataset.hasBody&&pages.length>1)continue;base.pageNumber=i+1;base.pageCount=pages.length;let fy=margin.Top+content-fh;for(const f of footers){put(section(f,base,report,data,options),margin.Left,fy);fy+=f.Height;}}
 measure.remove();if(options.strict&&options.missing.size)throw Error('Missing report data: '+[...options.missing].join(', '));
 await Promise.all([...target.querySelectorAll('img')].map(img=>img.decode()));document.documentElement.dataset.reportReady='true';const result={report:report.id,pages:pages.length,missing:[...options.missing],source_sha256:report.source_sha256};root.CnasReportResult=result;root.printReady=true;return result;
 }catch(error){root.printError=error.message;document.querySelectorAll('.rpt-measure').forEach(n=>n.remove());target.replaceChildren();throw error;}
}
root.CnasReports={render,context,sequence,displayed};
})(typeof globalThis!=='undefined'?globalThis:this);
