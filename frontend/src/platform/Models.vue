<script setup lang="ts">
import {ref,onMounted} from 'vue'
import {api,post,safe,type Row} from '../api/platformV1'
import Modal from '../components/platform/Modal.vue'
const presets:Record<string,string>={OpenAI:'https://api.openai.com/v1',DeepSeek:'https://api.deepseek.com/v1',Ollama:'http://host.docker.internal:11434/v1',vLLM:'http://host.docker.internal:8000/v1',兼容接口:''}
const rows=ref<Row[]>([]),form=ref<Row>(),busy=ref(false),result=ref('')
function load(){return safe(async()=>{rows.value=await api('inference')})}
function edit(r?:Row){
 form.value={provider:r?.provider||'OpenAI',endpoint:r?.endpoint||presets.OpenAI,name:r?.name||'',model:r?.model||'',timeout:r?.timeout_seconds||15,tokens:r?.max_tokens||512,default:r?.selected??true,key:''}
}
async function save(){
 busy.value=true
 await safe(async()=>{await post('inference',form.value);form.value=undefined;result.value='';await load()},'已保存模型')
 busy.value=false
}
async function test(name:string){
 busy.value=true;result.value='正在请求实际推理…'
 if(!await safe(async()=>{const v=await post('inference/run',{mode:'test',name});result.value=name+' · '+(v.answer?'推理成功 · '+v.answer:'未通过 · '+({network:'网络或超时，请检查出站配置',auth:'认证失败',provider:'服务拒绝请求，请检查模型名称',format:'响应格式错误',filtered:'响应为空或已过滤'} as Row)[v.reason])}))result.value='测试请求失败'
 busy.value=false
}
function drop(name:string){if(confirm('删除该模型与密钥？'))safe(async()=>{await post('inference/remove',{name});await load()})}
onMounted(load)
</script>
<template>
<section class="card pad stack" style="margin-bottom:18px">
<div class="block-head"><h2>我的推理模型</h2><button class="primary" @click="edit()">添加模型</button></div>
<p class="muted">用于智能运维报告解读和知识搜索问答。测试将发送一条固定短消息，可能产生费用。外部服务需要启用部署出站网络。</p>
<div class="row" v-for="r in rows" :key="r.name"><strong>{{r.name}}</strong><span class="tag" v-if="r.selected">默认</span>{{r.business_allowed?"可用于本地分析":"仅固定文本测试"}} · {{r.provider}} · {{r.model}} · {{r.timeout_seconds}} 秒 · {{r.max_tokens}} Tokens<span class="spacer"/><button :disabled="busy" @click="test(r.name)">测试连接与推理</button><button @click="edit(r)">编辑</button><button @click="drop(r.name)">删除</button></div>
<p class="notice" v-if="result">{{result}}</p>
</section>
<Modal v-if="form" title="配置推理模型" :busy="busy" @close="form=undefined" @submit="save">
<div class="stack">
<label>配置名称（同名覆盖）<input v-model.trim="form.name" required maxlength="60"/></label>
<label>服务类型<select v-model="form.provider" @change="form.endpoint=presets[form.provider];form.key=''"><option v-for="(_,p) in presets" :key="p">{{p}}</option></select></label>
<label>Base URL<input v-model.trim="form.endpoint" type="url" required @input="form.key=''"/></label>
<label>API Key（编辑时需重新填写，留空将清除）<input type="password" autocomplete="new-password" v-model.trim="form.key"/></label>
<label>模型名称<input required v-model.trim="form.model"/></label>
<div class="fields"><label>超时秒数<input type="number" required min="1" max="25" v-model.number="form.timeout"/></label><label>输出 Token 上限<input type="number" required min="1" max="8192" v-model.number="form.tokens"/></label></div>
<label class="check"><input type="checkbox" v-model="form.default"/>设为我的默认模型</label>
</div></Modal>
</template>
