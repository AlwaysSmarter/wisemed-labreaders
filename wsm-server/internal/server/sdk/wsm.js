/* WiseMED WSM browser SDK v1. No dependencies. JWTs stay in memory. */
(function (root) {
  'use strict';
  const error = (code, message, details) => Object.assign(new Error(message), {code, ...details});
  function claims(token) {
    try {
      const part = token.split('.')[1].replace(/-/g, '+').replace(/_/g, '/');
      return JSON.parse(new TextDecoder().decode(Uint8Array.from(atob(part.padEnd(Math.ceil(part.length / 4) * 4, '=')), c => c.charCodeAt(0))));
    } catch { throw error('invalid_token', 'JWT format invalid. Obtain a token from the WiseMED backend.'); }
  }
  function socketURL(value) {
    const url = new URL(value);
    if (url.protocol === 'https:') url.protocol = 'wss:';
    if (url.protocol !== 'wss:' && !(url.protocol === 'ws:' && ['localhost','127.0.0.1','[::1]'].includes(url.hostname))) throw error('invalid_url', 'Use wss:// (ws:// only on loopback).');
    if (url.username || url.password || url.search || url.hash) throw error('invalid_url', 'Credentials, query and fragment are not allowed in the WSM URL.');
    if (url.pathname === '/') url.pathname = '/ws';
    return url.href;
  }
  class Client {
    constructor(url, token, options = {}) {
      this.url = socketURL(url);
      this.options = {timeout:35000, connectTimeout:10000, reconnectDelay:30000, autoReconnect:true, autoConnect:true, ...options};
      this._token = token; this._pending = new Map(); this._generation = 0; this._stopped = false;
      this.isConnected = false; this.connectionID = ''; this.clients = [];
      this.onConnect = null; this.onDisconnect = null; this.onError = null; this.onTokenRequired = null;
      this.onEvent = null; this.onCommand = null; this.onReply = null; this.onPresence = null; this.onMessage = null;
      this._ready = null; this._ecard = null; this._topics = new Set();
      if(this.options.autoConnect) {
        this.ready = this.connect();
        this.ready.catch(() => {});
      } // Also available to callers via await ready / onError.
    }
    // Accessing ready is itself a request to connect; construction can stay lazy.
    get ready() { return this._ready || this.connect(); }
    set ready(value) { this._ready = value; }
    _emit(name, value) {
      if (typeof this[name] !== 'function') return;
      try { Promise.resolve(this[name](value)).catch(e => { if(name !== 'onError') this._emit('onError', e); }); }
      catch(e) { if(name !== 'onError') this._emit('onError', e); }
    }
    connect(token) {
      if (token !== undefined) this._token = token;
      if (this.isConnected) return Promise.resolve(this);
      if (this._connecting) return this.ready;
      this._stopped = false; clearTimeout(this._retry);
      this._connecting = true;
      const generation = ++this._generation;
      this.ready = new Promise((resolve, reject) => {
        this._resolveConnect = resolve; this._rejectConnect = reject;
      });
      this.ready.catch(() => {});
      this._helloTimer = setTimeout(() => {
        if(generation !== this._generation || !this._connecting) return;
        this._fail(error('connect_timeout','WSM token/hello timed out.'));
        this._ws?.close();
      }, this.options.connectTimeout);
      Promise.resolve().then(async () => {
        let jwt = this._token;
        if (typeof this.options.tokenProvider === 'function') jwt = await this.options.tokenProvider();
        if (generation !== this._generation || this._stopped || !this._connecting) return;
        const identity = claims(jwt); // Used only for hello; WSM verifies signature and permissions.
        if (identity.role !== 'browser' || !identity.client_id || !identity.exp) throw error('invalid_token', 'SDK requires a browser JWT with client_id and exp.');
        if (identity.exp * 1000 <= Date.now()) throw error('token_expired', 'Obtain a fresh JWT from WiseMED.');
        this._token = jwt; this._expires = identity.exp * 1000;
        const ws = new WebSocket(this.url, ['wsm.v1', 'wsm.jwt.' + jwt]); this._ws = ws;
        ws.onopen = () => {
          if (generation !== this._generation) return;
          ws.send(JSON.stringify({type:'hello',payload:{client_type:'browser',client_id:identity.client_id}}));
        };
        ws.onmessage = event => {
          if (generation !== this._generation) return;
          try { this._receive(JSON.parse(event.data)); }
          catch(e) { this._emit('onError', e); }
        };
        ws.onerror = () => { if(generation === this._generation) this._emit('onError',error('websocket_error','WebSocket failed. Check WSM logs for JWT, Origin and proxy diagnostics.')); };
        ws.onclose = event => {
          if (generation !== this._generation) return;
          this._fail(error('disconnected','WSM disconnected.',{closeCode:event.code}));
          this._emit('onDisconnect',{code:event.code,reason:event.reason,wasClean:event.wasClean});
          this._scheduleReconnect();
        };
      }).catch(e => {
        if(generation !== this._generation) return;
        this._fail(e); this._emit('onError',e); this._scheduleReconnect();
      });
      return this.ready;
    }
    _scheduleAuthRefresh(delay) {
      clearTimeout(this._authTimer);
      if(!this.isConnected || !this._authRefreshSupported || typeof this.options.tokenProvider !== 'function') return;
      const remaining = this._expires - Date.now();
      if(remaining <= 0) return;
      this._authTimer = setTimeout(()=>this._refreshAuth(),delay ?? Math.max(1000,remaining - Math.min(60000,remaining / 2)));
    }
    async _refreshAuth() {
      const generation = this._generation;
      try {
        const token = await this.options.tokenProvider();
        if(generation !== this._generation || !this.isConnected) return;
        const identity = claims(token);
        if(!identity.exp || identity.exp * 1000 <= this._expires) throw error('token_not_renewed','Token provider did not extend WSM authentication.');
        await this._request('auth.refresh',{token},undefined,'auth_refreshed');
        if(generation !== this._generation || !this.isConnected) return;
        this._token = token; this._expires = identity.exp * 1000;
        this._scheduleAuthRefresh();
      } catch(e) {
        if(generation !== this._generation || !this.isConnected) return;
        this._emit('onError',e); this._scheduleAuthRefresh(5000);
      }
    }
    _scheduleReconnect() {
      if (this._stopped || !this.options.autoReconnect) return;
      if (typeof this.options.tokenProvider !== 'function' && (!this._expires || this._expires <= Date.now())) {
        this._emit('onTokenRequired',{}); return;
      }
      clearTimeout(this._retry);
      this._retry = setTimeout(() => this.connect(), this.options.reconnectDelay);
    }
    _fail(e) {
      this._resetECard(); clearTimeout(this._authTimer);
      clearTimeout(this._helloTimer); this.isConnected = false; this._connecting = false;
      this.connectionID = ''; this.clients = [];
      this._rejectConnect?.(e); this._resolveConnect = this._rejectConnect = null;
      for (const pending of this._pending.values()) { clearTimeout(pending.timer); pending.reject(e); }
      this._pending.clear();
    }
    disconnect() {
      this._stopped = true; ++this._generation; clearTimeout(this._retry);
      const active = this.isConnected || this._connecting;
      this._fail(error('disconnected','Disconnected by application.')); this._ws?.close();
      if(active) this._emit('onDisconnect',{code:1000,reason:'manual',wasClean:true});
    }
    reconnect(token) { this.disconnect(); return this.connect(token); }
    _receive(message) {
      const p = message.payload || {};
      if (message.type === 'hello_ack' && this._connecting) {
        clearTimeout(this._helloTimer); this._connecting = false; this.isConnected = true;
        this.connectionID = p.connection_id; this._resolveConnect?.(this);
        this._resolveConnect = this._rejectConnect = null;
        this._authRefreshSupported = p.auth_refresh === true;
        this._scheduleAuthRefresh();
        for(const topic of this._topics) this.subscribe(topic).catch(e=>this._emit('onError',e));
        if(this._ecard) this._restoreECard().catch(e=>this._emit('onError',e));
        this._emit('onConnect',p); return;
      }
      if(message.type === 'presence' && this._ecard && p.equipment_id && String(p.equipment_id) === this._ecard.equipmentID) {
        if(p.event === 'disconnected' && p.connection_id === this._ecard.peer) this._resetECard();
        if(p.event === 'connected') this._restoreECard().catch(e=>this._emit('onError',e));
      }
      const pending = this._pending.get(message.correlation_id || message.request_id);
      if (pending) {
        const sender = message.connection_id || p.sender_connection_id;
        const serverMessage = !sender;
        let failure;
        let done = false;
        if (message.type === 'error' && serverMessage) { failure=error(p.code||'wsm_error',p.message||'WSM request failed.'); done=true; }
        else if (message.type === 'command_ack' && serverMessage && pending.expected === 'reply') {
          if(p.recipients === 0) { failure=error('no_recipient','Target offline or unavailable.'); done=true; }
        } else if (message.type === pending.expected && (pending.peer ? sender === pending.peer : serverMessage)) {
          done=true;
          if(p.ok === false) failure=error('operation_failed',typeof p.error === 'string'?p.error:(p.error?.message||'Operation refused.'),{response:p});
        }
        if(done) {
          clearTimeout(pending.timer); this._pending.delete(pending.id);
          if(failure) pending.reject(failure); else pending.resolve(message.type === 'command_ack' ? {...p,requestID:pending.id} : p);
        }
      }
      this._emit('onMessage',message);
      const callback = {event:'onEvent',command:'onCommand',reply:'onReply',presence:'onPresence'}[message.type];
      if(callback) this._emit(callback,message);
    }
    async _request(type, payload = {}, target, expected = 'reply', peer, timeout, correlationID) {
      await (this.options.autoConnect === false ? this.connect() : this.ready);
      if(!this.isConnected) throw error('disconnected','WSM is not connected.');
      if(this._pending.size >= 256) throw error('busy','Too many outstanding requests.');
      const id = crypto.randomUUID();
      return new Promise((resolve,reject) => {
        const timer = setTimeout(() => {this._pending.delete(id);reject(error('timeout','Request timed out; execution may have occurred. Do not automatically replay.',{requestID:id}));},timeout ?? this.options.timeout);
        this._pending.set(id,{id,resolve,reject,timer,expected,peer});
        try {this._ws.send(JSON.stringify({type,request_id:id,...(correlationID?{correlation_id:correlationID}:{}),...(target?{target}:{}),payload}));}
        catch(e) {clearTimeout(timer);this._pending.delete(id);reject(e);}
      });
    }
    ping() { return this._request('ping',{},undefined,'pong'); }
    serverCommand(command,args = {}) {return this._request('command',{command,args},{mode:'server'});}
    serverStatus() {return this.serverCommand('server.status');}
    equipmentStatus(ids) {return this.serverCommand('equipment.status',Array.isArray(ids)?{equipment_ids:ids.map(String)}:{equipment_id:String(ids)});}
    controlTicket(equipmentID, connectionID) {return this.serverCommand('control.ticket',{equipment_id:String(equipmentID),...(connectionID?{connection_id:String(connectionID)}:{})});}
    async listClients(filters = {}) {
      if(!filters || typeof filters !== 'object' || Array.isArray(filters) || Object.entries(filters).some(([k,v])=>!['client_id','reader_id','client_type'].includes(k)||typeof v!=='string')) throw error('invalid_filter','Use string client_id, reader_id and/or client_type filters.');
      const data = await this._request('list_connections',filters,undefined,'connections');
      const matches = c=>Object.entries(filters).every(([k,v])=>!v||c[k]===v);
      const clients = (data.connections || []).map(c => ({...c,connectionID:c.id,clientID:c.client_id,clientType:c.client_type,equipmentID:c.equipment_id,readerID:c.reader_id,display_name:c.display_name?.trim()||c.client_id||c.reader_id||'',displayName:c.display_name?.trim()||c.client_id||c.reader_id||''})).filter(matches);
      // A filtered refresh must not erase terminals used by other shared consumers.
      this.clients = [...this.clients.filter(c=>!matches(c)), ...clients];
      return clients;
    }
    async getClientsByType(type, filters = {}) {
      if(typeof type !== 'string') throw error('invalid_type','Client type must be a string.');
      const matches = (await this.listClients({...filters,client_type:type})).filter(c => c.clientType === type);
      return matches.length ? matches : null;
    }
    async _target(client) {
      if(Array.isArray(client)) throw error('ambiguous_target','Select one client, or pass the array to callAPI for explicit fan-out.');
      if(client && typeof client === 'object' && (client.connectionID || client.id)) return {mode:'connection',connection_id:client.connectionID||client.id};
      if(typeof client !== 'string') throw error('invalid_target','Use a client object, clientID or connectionID.');
      const clients = await this.listClients();
      const matches = clients.filter(c => c.connectionID === client || c.clientID === client);
      if(matches.length !== 1 && !(matches.length>1 && matches.every(c=>c.clientType==='siui-bridge'))) throw error(matches.length?'ambiguous_target':'no_recipient',matches.length?'Multiple sessions use this clientID; select a client object.':'Client not connected.');
      return {mode:'connection',connection_id:matches[0].connectionID};
    }
    async command(client,command,args = {},options = {}) {
      const target = await this._target(client);
      return this._request('command',{command,args},target,'reply',target.connection_id,options.timeout);
    }
    callAPI(client,path,params = {},onFail,onSuccess) {
      const promise = (async () => {
        if(Array.isArray(client)) return Promise.all(client.map(c => this.callAPI(c,path,params)));
        const opts = params || {};
        const method = (opts.method || 'GET').toUpperCase();
        if(!['GET','HEAD','POST','PUT','PATCH','DELETE'].includes(method)) throw error('invalid_method','Unsupported HTTP method.');
        if(typeof path !== 'string' || !path.startsWith('/') || path.startsWith('//')) throw error('invalid_path','Use a relative data API path.');
        if(opts.query) { const query = new URLSearchParams(opts.query).toString(); if(query) path += (path.includes('?')?'&':'?')+query; }
        const args = {method,path};
        for(const field of ['body','body_base64','content_type']) if(opts[field] !== undefined) args[field]=opts[field];
        if(opts.ecardEvents !== false && /^\/api\/ecard\//.test(path) && path.split('?')[0] !== '/api/ecard/events/subscribe') await this.selectECard(client);
        const response = await this.command(client,'api.request',args,{timeout:opts.timeout});
        if(response.kind !== 'api.response' || !Number.isInteger(response.status)) throw error('invalid_response','Expected api.response.',{response});
        if(response.status < 200 || response.status >= 300) throw error('http_error',`Remote API returned HTTP ${response.status}.`,{status:response.status,response});
        if(response.body_base64 !== undefined) response.bytes=Uint8Array.from(atob(response.body_base64),c=>c.charCodeAt(0));
        return response;
      })();
      if(onSuccess || onFail) promise.then(value => {if(onSuccess) onSuccess(value);},e => {if(onFail) onFail(e);else this._emit('onError',e);}).catch(e => this._emit('onError',e));
      return promise;
    }
    // A station selection owns one hardware subscription; discovery never subscribes.
    async selectECard(client) {
      await this.ready;
      const target = await this._target(client);
      let known = (typeof client === 'object' && (client.equipmentID || client.equipment_id)) ? client : this.clients.find(c=>c.connectionID === target.connection_id);
      if(!known && this._ecard?.peer !== target.connection_id) known = (await this.listClients()).find(c=>c.connectionID === target.connection_id);
      let selected = this._ecard;
      if(!selected || selected.peer !== target.connection_id) {
        const equipmentID = String(known?.equipmentID || known?.equipment_id || '');
        if(selected && equipmentID && selected.equipmentID === equipmentID) {
          this._resetECard(); selected.peer = target.connection_id;
        } else {
          this.clearECard();
          selected = this._ecard = {peer:target.connection_id,equipmentID,subscription:null,pending:null,timer:null,version:0};
        }
      }
      if(selected.subscription) return selected.subscription;
      return this._subscribeECard(selected);
    }
    async simulateCardInsert(cnp, cid, cardNumber) {
      await this.ready;
      if(!this._ecard) throw error('ecard_not_selected','Select an eCard station first.');
      return this.callAPI({id:this._ecard.peer},'/api/ecard/simulate-card-insert',{
        method:'POST',body:{cnp,cid,card_number:cardNumber}
      });
    }
    _resetECard() {
      const selected = this._ecard;
      if(!selected) return;
      clearTimeout(selected.timer); selected.subscription = null; selected.pending = null; selected.version++;
    }
    async clearECard() {
      const selected = this._ecard;
      if(!selected) return;
      this._ecard = null; clearTimeout(selected.timer); selected.version++;
      if(selected.subscription && this.isConnected) {
        try { await this.callAPI({id:selected.peer},'/api/ecard/events/subscribe',{method:'DELETE',body:{subscription_id:selected.subscription}}); }
        catch(e) { this._emit('onError',e); }
      }
    }
    async _restoreECard() {
      const selected = this._ecard;
      if(!selected || !this.isConnected) return;
      let clients;
      try { clients = await this.listClients(); }
      catch(e) {
        if(this._ecard === selected && this.isConnected) {
          clearTimeout(selected.timer);
          selected.timer = setTimeout(()=>this._restoreECard().catch(err=>this._emit('onError',err)),30000);
        }
        throw e;
      }
      if(this._ecard !== selected || !this.isConnected) return;
      const matches = clients.filter(c=>selected.equipmentID ? String(c.equipmentID) === selected.equipmentID : c.connectionID === selected.peer);
      if(matches.length !== 1) return; // Wait for the selected station's presence, never select another.
      if(selected.peer !== matches[0].connectionID) { this._resetECard(); selected.peer = matches[0].connectionID; }
      if(!selected.subscription) await this._subscribeECard(selected);
    }
    _subscribeECard(selected, renew = false) {
      if(this._ecard !== selected || !this.isConnected) return Promise.resolve();
      if(selected.pending) return selected.pending;
      const version = selected.version, generation = this._generation, peer = selected.peer;
      const current = ()=>this._ecard === selected && selected.version === version && this.isConnected;
      const request = async subscription => {
        const result = await this.callAPI({id:peer},'/api/ecard/events/subscribe',{
          method:'POST',body:{hardware:true,...(subscription?{subscription_id:subscription}:{})}
        });
        const body = typeof result.body === 'string' ? JSON.parse(result.body) : result.body;
        if(!body?.subscription_id) throw error('invalid_response','Missing eCard subscription ID.');
        return body.subscription_id;
      };
      selected.pending = (async()=>{
        try {
          let subscription;
          try { subscription = await request(renew ? selected.subscription : null); }
          catch(e) {
            if(!renew || e.status !== 404 || !current()) throw e;
            subscription = await request(null); // Lease expired, only subscription creation is retried.
          }
          if(!current()) {
            if(this.isConnected && this._generation === generation) {
              this.callAPI({id:peer},'/api/ecard/events/subscribe',{method:'DELETE',body:{subscription_id:subscription}}).catch(e=>this._emit('onError',e));
            }
            throw error('ecard_selection_changed','eCard selection or connection changed during subscription.');
          }
          selected.subscription = subscription;
          clearTimeout(selected.timer);
          selected.timer = setTimeout(()=>this._subscribeECard(selected,true).catch(e=>this._emit('onError',e)),20*60*1000);
          return subscription;
        } catch(e) {
          if(current()) {
            clearTimeout(selected.timer);
            selected.timer = setTimeout(()=>this._subscribeECard(selected,!!selected.subscription).catch(err=>this._emit('onError',err)),30000);
          }
          throw e;
        } finally { if(current()) selected.pending = null; }
      })();
      return selected.pending;
    }
    async subscribe(topic) {
      const result = await this._request('subscribe',{topic},undefined,'subscribe_ack');
      this._topics.add(topic); return result;
    }
    async unsubscribe(topic) {
      const result = await this._request('unsubscribe',{topic},undefined,'unsubscribe_ack');
      this._topics.delete(topic); return result;
    }
    // Advanced routing returns queue ACK only; peer replies arrive via onReply.
    send(type,target,payload = {}) {
      if(target?.mode === 'server') return Promise.reject(error('invalid_target','Use serverCommand() for server operations.'));
      if(!['command','event'].includes(type)) return Promise.reject(error('invalid_type','send supports command and event. Use reply() for responses.'));
      return this._request(type,payload,target,'command_ack');
    }
    reply(message,payload) {
      const peer = message.connection_id || message.payload?.sender_connection_id;
      if(!peer || !message.request_id) return Promise.reject(error('invalid_request','Expected a received command.'));
      return this._request('reply',payload,{mode:'connection',connection_id:peer},'command_ack',undefined,undefined,message.request_id);
    }
  }
  function WSMServer(url,token,options) {return new Client(url,token,options);}
  WSMServer.Client = Client;
  if(typeof module !== 'undefined' && module.exports) module.exports = WSMServer;
  else root.WSMServer = WSMServer;
})(typeof globalThis !== 'undefined' ? globalThis : window);
