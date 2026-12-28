// SPDX-License-Identifier: AGPL-3.0-only
import {useEffect, useRef} from 'react'
import {createRoot} from 'react-dom/client'
import {mount} from './app'
function Drive(){
 const host=useRef<HTMLDivElement>(null)
 useEffect(()=>mount(host.current!),[])
 return <div ref={host}/>
}
createRoot(document.getElementById('root')!).render(<Drive/>)
