const assert = require('node:assert/strict'), fs=require('node:fs'), vm=require('node:vm');
function run(id) {
 const streams=[], timers=new Map(), win={}, state={reload:0,themes:[],modes:[],settings:[]}; let last=0;
 class ES { static CLOSED=2; constructor(url){assert.equal(url,'/events/theme'); this.handlers={};streams.push(this)} addEventListener(k,cb){this.handlers[k]=cb} close(){this.readyState=2} fire(k,data){this.handlers[k](data)} }
 const window={addEventListener:(k,cb)=>win[k]=cb, location:{reload:()=>state.reload++}};
 const ctx={EventSource:ES,window,document:{documentElement:{dataset:{dockInstance:id}}},setTimeout:cb=>{timers.set(++last,cb);return last},clearTimeout:n=>timers.delete(n)};
 vm.runInNewContext(fs.readFileSync('ui/shared/api.js','utf8'),ctx);
 ctx.connectDockEvents(v=>state.themes.push(v), mode=>state.modes.push(mode), {onAppSettings: data=>state.settings.push(data)});
 return {streams,timers,state,win,theme:(v)=>streams.at(-1).fire('theme',{lastEventId:v,data:'dark'}),tick(){for(const [key,cb] of Array.from(timers)){timers.delete(key);cb()}}};
}
let h=run('101');h.theme('202');h.theme('202');assert.equal(h.state.reload,1); // stale first connection
h=run('101');h.theme('101');assert.equal(h.state.reload,0);assert.deepEqual(h.state.themes,['dark']);
let s=h.streams[0];s.readyState=0;s.fire('error');assert.equal(h.timers.size,0);s.readyState=2;s.fire('error');s.fire('error');assert.equal(h.timers.size,1);
h.tick();
assert.equal(h.streams.length,2);
s.fire('app-settings', {data:'{"old":true}'});
const current = h.streams[1];
current.fire('app-settings', {data:'invalid'});
current.fire('app-settings', {data:'{"current":true}'});
assert.equal(h.state.settings.length, 1);
assert.equal(h.state.settings[0].current, true);
current.fire('chat-mode', {data:'{"emojiOnly":true,"slowSec":30}'});
assert.equal(h.state.modes[0].emojiOnly, true);
assert.equal(h.state.modes[0].slowSec, 30);
h.theme('101');assert.equal(h.state.reload,0);h.theme('202');assert.equal(h.state.reload,1);
h=run(undefined);h.theme('101');h.theme('202');assert.equal(h.state.reload,1);
h=run('101');h.streams[0].readyState=2;h.streams[0].fire('error');h.win.pagehide();h.tick();assert.equal(h.streams.length,1);
console.log('PASS: first handshake, normal event, native retry, terminal reconnect + duplicate suppression, process replacement, unmarked dock, teardown');
