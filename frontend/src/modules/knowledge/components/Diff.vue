<script setup lang="ts">
import {computed} from 'vue'
const props=defineProps<{before:string,after:string}>()
// Bound the matrix. Large documents fall back to a linear prefix/suffix diff.
const rows=computed(()=>{
 const a=props.before.split('\n'),b=props.after.split('\n')
 let start=0,m=a.length,n=b.length
 while(start<m&&start<n&&a[start]===b[start])start++
 while(m>start&&n>start&&a[m-1]===b[n-1]){m--;n--}
 const out:{value:string,sign:string}[]=[]
 const h=m-start,w=n-start
 let i=0,j=0
 if((h+1)*(w+1)<=1200000&&h<5000&&w<5000){
  const c=Array.from({length:h+1},()=>new Uint32Array(w+1))
  for(let x=h-1;x>=0;x--)for(let y=w-1;y>=0;y--)c[x][y]=a[x+start]===b[y+start]?c[x+1][y+1]+1:Math.max(c[x+1][y],c[x][y+1])
  while(i<h&&j<w){
   if(a[start+i]===b[start+j]){i++;j++}
   else if(c[i+1][j]>=c[i][j+1])out.push({sign:'−',value:a[start+i++]})
   else out.push({sign:'+',value:b[start+j++]})
  }
 }
 while(i<h)out.push({sign:'−',value:a[start+i++]})
 while(j<w)out.push({sign:'+',value:b[start+j++]})
 return out
})
</script>
<template>
<p v-if="!rows.length" class="muted">正文无变化</p>
<div v-else class="diff"><div v-for="(r,i) in rows" :key="i" :style="{color:r.sign==='+'?'var(--green)':'var(--red)'}">{{r.sign}} {{r.value}}</div></div>
</template>
<style scoped>.diff{padding:12px;background:var(--tint);white-space:pre-wrap;overflow-wrap:anywhere;font-family:monospace;max-height:38vh;overflow:auto}</style>
