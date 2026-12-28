// SPDX-License-Identifier: AGPL-3.0-only
import {request,type IncomingMessage,type ServerResponse} from 'node:http'

// Preserve the browser Origin and cookies for the backend's form_post checks.
export function appleCallback(req:IncomingMessage,res:ServerResponse,index:()=>Promise<string>){
 if(req.method!=='POST'||req.url?.split('?')[0]!=='/api/v1/auth/apple/callback'||!req.headers.accept?.includes('text/html'))return false
 const failed=()=>{if(!res.writableEnded)res.writeHead(303,{'Cache-Control':'no-store',Location:'/#/login/failed'}).end()}
 const upstream=request({host:'127.0.0.1',port:8080,path:req.url,method:req.method,headers:{...req.headers,host:'127.0.0.1:8080'}},reply=>{
 if(reply.headers['set-cookie'])res.setHeader('Set-Cookie',reply.headers['set-cookie'])
 if(reply.statusCode===303){
 reply.resume()
 res.writeHead(303,{'Cache-Control':'no-store',Location:reply.headers.location?.endsWith('/#/settings')?'/#/settings':'/#/files'}).end()
 return
 }
 if(reply.statusCode!==202){reply.resume();failed();return}
 let json=''
 reply.on('error',failed)
 reply.on('data',chunk=>{json+=chunk})
 reply.on('end',async()=>{
 try{
 const {challengeId}=JSON.parse(json)
 if(typeof challengeId!=='string'||!/^[a-zA-Z0-9_-]{20,128}$/.test(challengeId))return failed()
 const html=(await index()).replace('</head>','<meta name="drive-challenge" content="'+challengeId+'"></head>')
 res.writeHead(200,{'Content-Type':'text/html; charset=utf-8','Cache-Control':'no-store'}).end(html)
 }catch{failed()}
 })
 })
 upstream.on('error',failed)
 req.pipe(upstream)
 return true
}
