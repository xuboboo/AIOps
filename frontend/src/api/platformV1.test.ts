import {test,expect,vi} from 'vitest'
import {auth,can,createGroups,newId,query} from './platformV1'
test('exact group and action required',()=>{
  auth.user={id:'u',admin:false,username:'reader',display_name:'Reader',groups:[{id:'alpha'},{id:'beta'}],contact:'',settings:{body:{},version:1},company:{},prefs:{}}
  auth.access=[{permission:'sample.host.create',resource_id:'alpha'},{permission:'sample.host.read',resource_id:'beta'}]
  expect(createGroups('sample.host.create')).toEqual([{id:'alpha'}])
  expect(can('sample.host.update','alpha')).toBe(false)
  expect(can('sample.host.create','beta')).toBe(false)
})
test('query preserves zero, escapes separators',()=>{
 expect(query({name:'a&b',page:0,q:undefined})).toBe('name=a%26b&page=0')
})
test('idempotency ids work in plain-HTTP non-secure contexts without randomUUID',()=>{
 vi.stubGlobal('crypto',{getRandomValues:(bytes:Uint8Array)=>{bytes.forEach((_,i)=>bytes[i]=i);return bytes}})
 try{
  expect(newId()).toBe('00010203-0405-4607-8809-0a0b0c0d0e0f')
 }finally{
  vi.unstubAllGlobals()
 }
})
