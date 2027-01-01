// The Fever volume is read only when the remote's volume drawer is actually opened.
window.feverRemote = (() => {
  const slider=document.getElementById('remote-fever-volume'), label=document.getElementById('remote-fever-volume-label');
  if(!slider||!label)return {};
  let revision=0,channel='',confirmed=null,enabled=false,busy=false,dragging=false;
  const flagKeys=['activationAlertActive','levelAchievedAlertActive','bestLevelAlertActive'];let flags={};
  const account=()=>typeof userChannelId==='string'?userChannelId:'';
  const current=(ch,rev)=>!!ch&&ch===channel&&ch===account()&&rev===revision;
  const valid=n=>typeof n==='number'&&Number.isFinite(n)&&n>=0&&n<=100;
  function render(){
    slider.disabled=busy||!enabled||!valid(confirmed);
    slider.title=confirmed==null?'볼륨 상태 미확인':enabled?'':'피버 타임 알림이 모두 꺼져 있어요.';
    if(!dragging||slider.disabled){dragging=false;if(valid(confirmed))slider.value=confirmed;
    label.textContent=valid(confirmed)?confirmed+'%':'—';}
  }
  function close(){revision++;channel='';confirmed=null;enabled=busy=dragging=false;flags={};render();}
  async function open(){
    const ch=account();if(!ch)return;
    const rev=++revision;channel=ch;confirmed=null;enabled=false;busy=true;dragging=false;flags={};render();
    try{
      const res=await chzzkApi.getFeverAlert(ch);if(!res.ok)throw new Error('alert');
      const a=await res.json();if(!current(ch,rev))return;
      for(const k of flagKeys)if(typeof a[k]==='boolean')flags[k]=a[k];
      enabled=Object.values(flags).some(x=>x===true);confirmed=valid(a.alertVolume)?a.alertVolume:null;
    }catch{if(current(ch,rev)){confirmed=null;enabled=false;}}
    finally{if(current(ch,rev)){busy=false;render();}}
  }
  slider.addEventListener('input',()=>{
    if(!slider.disabled){dragging=true;label.textContent=slider.value+'%';}
  });
  slider.addEventListener('pointercancel',()=>{dragging=false;render();});
  slider.addEventListener('change',async()=>{
    dragging=false;if(slider.disabled||busy)return;
    const value=Number(slider.value),ch=channel,rev=revision;
    if(!current(ch,rev)||!Number.isInteger(value)||value<0||value>100)return;
    if(value===confirmed){render();return;}
    busy=true;slider.disabled=true;
    try{
      const res=await chzzkApi.patchFeverAlert({alertVolume:value},ch);if(!res.ok)throw new Error('patch');
      if(!current(ch,rev))return;
      confirmed=value;showToast('볼륨 조절 완료','info','피버 타임: '+value+'%');
    }catch{if(current(ch,rev))showToast('볼륨 조절 실패','error','피버 타임 볼륨을 다시 확인해 주세요.');}
    finally{if(current(ch,rev)){busy=false;render();}}
  });
  function syncDraft(value){if(!slider.disabled&&current(channel,revision)&&!busy&&valid(Number(value)))label.textContent=value+'%';}
  function onEvent(data){if(data?.kind!=='fever-alert'||data.channelId!==channel||!current(channel,revision)||confirmed==null)return;
    for(const k of flagKeys)if(typeof data.item?.[k]==='boolean')flags[k]=data.item[k];
    enabled=Object.values(flags).some(x=>x===true);
    if(!busy&&valid(data.item?.alertVolume))confirmed=data.item.alertVolume;
    if(!busy)render();
  }
  render();return {open,close,syncDraft,onEvent};
})();
