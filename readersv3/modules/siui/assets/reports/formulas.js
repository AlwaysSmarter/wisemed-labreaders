/* Portable evaluator for the expression subset actually present in the 22 source RPTs.
 * Parses data, never evals JavaScript. Unknown syntax/functions fail closed. */
(function(root){'use strict';
const cache=new Map(), str=v=>v==null?'':String(v), NULL=Symbol('crystal-null');
function parse(source){
 if(cache.has(source))return cache.get(source);
 const t=[];let i=0;
 while(i<source.length){
  const s=source.slice(i);let m;
  if((m=/^\s+|^\/\/[^\n]*/.exec(s))){i+=m[0].length;continue;}
  if(s[0]==='"'||s[0]==="'"){const q=s[0];let v='';i++;let closed=false;while(i<source.length){if(source[i]===q){i++;if(source[i]===q){v+=q;i++;}else{closed=true;break;}}else v+=source[i++];}if(!closed)throw Error('Unclosed formula string');t.push(['v',v]);continue;}
  if((m=/^\{([^}]+)\}/.exec(s))){t.push(['f',m[1]]);i+=m[0].length;continue;}
  if((m=/^\d+(?:\.\d+)?/.exec(s))){t.push(['v',Number(m[0])]);i+=m[0].length;continue;}
  if((m=/^[A-Za-z_][A-Za-z_0-9]*/.exec(s))){t.push(['w',m[0].toLowerCase()]);i+=m[0].length;continue;}
  if((m=/^(?:<>|>=|<=|[=><+\-*/\\^&(),\[\];])/.exec(s))){t.push(['o',m[0]]);i+=m[0].length;continue;}
  throw Error('Unsupported formula token: '+s.slice(0,40));
 }
 let p=0;const peek=()=>t[p]?.[1],take=x=>{if(peek()!==x)throw Error('Expected '+x+' in '+source);p++;};
 const bp={or:1,and:2,'=':3,'<>':3,'>':3,'<':3,'>=':3,'<=':3,'&':4,'+':4,'-':4,'*':5,'/':5,'\\':5,mod:5,'^':6};
 function expr(min=0){
  const tok=t[p++];if(!tok)throw Error('Incomplete formula: '+source);let n;
  if(tok[0]==='v')n=['v',tok[1]];
  else if(tok[0]==='f')n=['f',tok[1]];
  else if(tok[1]==='if'){const c=expr();take('then');const a=expr();let b=['v',''];if(peek()==='else'){p++;b=expr();}n=['if',c,a,b];}
  else if(tok[1]==='not')n=['not',expr(3)];
  else if(tok[1]==='-')n=['neg',expr(6)];
  else if(tok[1]==='('){n=expr();take(')');}
  else if(tok[1]==='['){const a=[];if(peek()!==']'){do{a.push(expr());if(peek()!==',')break;p++;}while(true);}take(']');n=['array',...a];}
  else if(tok[0]==='w'){
   if(tok[1]==='true'||tok[1]==='false')n=['v',tok[1]==='true'];
   else if(peek()==='('){p++;const a=[];if(peek()!==')'){do{a.push(expr());if(peek()!==',')break;p++;}while(true);}take(')');n=['call',tok[1],...a];}
   else n=['symbol',tok[1]];
  }else throw Error('Unsupported formula expression '+JSON.stringify(tok));
  while(p<t.length){
   if(peek()==='['){p++;const index=expr();take(']');n=['index',n,index];continue;}
   const op=peek(),prec=bp[op];if(prec===undefined||prec<min)break;p++;n=['op',op,n,expr(prec+(op==='^'?0:1))];
  }return n;
 }
 const ast=t.length?expr():['v',''];if(peek()===';')p++;if(p!==t.length)throw Error('Unparsed formula: '+source.slice(0,120));cache.set(source,ast);return ast;
}
function date(v){if(v instanceof Date)return v;const d=new Date(v);if(!Number.isFinite(d.getTime()))throw Error('Invalid date '+v);return d;}
function format(v,f){
 if(v instanceof Date){const dd=String(v.getUTCDate()).padStart(2,'0'),MM=String(v.getUTCMonth()+1).padStart(2,'0'),yyyy=String(v.getUTCFullYear());const result=str(f||'M/d/yy').replace(/yyyy|yy|MM|dd|d|M/g,k=>({yyyy,yy:yyyy.slice(-2),MM,dd,d:String(v.getUTCDate()),M:String(v.getUTCMonth()+1)})[k]);if(f!==undefined||v.dateOnly)return result;const h=v.getUTCHours();return result+' '+(h%12||12)+':'+String(v.getUTCMinutes()).padStart(2,'0')+':'+String(v.getUTCSeconds()).padStart(2,'0')+' '+(h<12?'AM':'PM');}
 if(typeof v==='number'){let digits=f===undefined?2:typeof f==='number'?f:((str(f).split('.')[1]||'').length);return v.toLocaleString('en-US',{minimumFractionDigits:digits,maximumFractionDigits:digits,useGrouping:typeof f!=='string'});}return str(v);
}
function run(n,env){
 const e=x=>run(x,env),args=()=>n.slice(2).map(e),req=v=>{if(v===null||v===undefined)throw NULL;return v;};
 switch(n[0]){
 case'v':return n[1];case'f':return env.field(n[1]);case'if':return e(n[req(e(n[1]))?2:3]);case'not':return !req(e(n[1]));case'neg':return -req(e(n[1]));case'array':return n.slice(1).map(e);
 case'index':{const a=req(e(n[1])),i=e(n[2]);if(i<1||i>a.length)return '';return a[i-1];}
 case'symbol':if(n[1]==='currentfieldvalue')return env.current;if(n[1]==='defaultattribute')return env.defaultValue;if(n[1]==='crsingleline')return 'Single';if(n[1]==='recordnumber')return env.recordNumber||1;if(n[1]==='pagenumber')return env.pageNumber||1;if(n[1]==='totalpagecount')return env.pageCount||1;throw Error('Unknown symbol '+n[1]);
 case'op':{
  const op=n[1],a=e(n[2]);if(op==='and')return !!req(a)&&!!req(e(n[3]));if(op==='or')return !!req(a)||!!req(e(n[3]));const b=e(n[3]);req(a);req(b);
  switch(op){case'+':return a+b;case'&':return str(a)+str(b);case'-':return a-b;case'*':return a*b;case'/':return a/b;case'\\':return Math.trunc(a/b);case'mod':return a%b;case'^':return a**b;case'=':return a==b;case'<>':return a!=b;case'>':return a>b;case'<':return a<b;case'>=':return a>=b;case'<=':return a<=b;}break;
 }
 case'call':{
  if(n[1]==='iif')return e(n[req(e(n[2]))?3:4]);
  const a=args();if(n[1]==='isnull')return a[0]==null;a.forEach(req);
  switch(n[1]){
  case'mid':return str(a[0]).substr(Math.max(0,a[1]-1),a[2]);case'left':return str(a[0]).slice(0,a[1]);case'right':return a[1]===0?'':str(a[0]).slice(-a[1]);
  case'len':case'length':case'count':case'ubound':return a[0].length;
  case'trim':return str(a[0]).trim();case'ltrim':return str(a[0]).trimStart();case'rtrim':return str(a[0]).trimEnd();case'uppercase':return str(a[0]).toUpperCase();case'lowercase':return str(a[0]).toLowerCase();
  case'replace':return str(a[0]).split(str(a[1])).join(str(a[2]));case'split':return str(a[0]).split(str(a[1]));case'instr':return str(a[0]).indexOf(str(a[1]))+1;
  case'cstr':case'totext':return format(a[0],a[1]);case'chr':return String.fromCharCode(a[0]);case'datevalue':{const d=new Date(date(a[0]));d.dateOnly=true;return d;}case'datediff':if(a[0]!=='d')throw Error('Unsupported DateDiff unit');return Math.round((date(a[2])-date(a[1]))/86400000);
  case'b2i':return a[0]?1:0;case'iva':return a[0]>=1&&a[0]<=a[2].length&&a[2][a[0]-1]==a[1];
  default:throw Error('Unsupported formula function '+n[1]);
  }
 }
 }throw Error('Invalid formula AST');
}
function evaluate(source,env){try{return run(parse(source),env);}catch(e){if(e===NULL)return null;throw e;}}
const api={parse,evaluate,format};if(typeof module!=='undefined')module.exports=api;root.CnasFormula=api;
})(typeof globalThis!=='undefined'?globalThis:this);
