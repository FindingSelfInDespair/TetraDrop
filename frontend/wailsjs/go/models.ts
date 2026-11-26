export namespace main {
	
	export class LogEntry {
	    time: string;
	    text: string;
	    level: string;
	
	    static createFrom(source: any = {}) {
	        return new LogEntry(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.time = source["time"];
	        this.text = source["text"];
	        this.level = source["level"];
	    }
	}
	export class ChatMessage {
	    id: string;
	    sender: string;
	    device: string;
	    text: string;
	    time: string;
	
	    static createFrom(source: any = {}) {
	        return new ChatMessage(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.sender = source["sender"];
	        this.device = source["device"];
	        this.text = source["text"];
	        this.time = source["time"];
	    }
	}
	export class ReceivedFile {
	    id: string;
	    name: string;
	    path: string;
	    size: number;
	    receivedAt: string;
	    category: string;
	    ext: string;
	
	    static createFrom(source: any = {}) {
	        return new ReceivedFile(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.name = source["name"];
	        this.path = source["path"];
	        this.size = source["size"];
	        this.receivedAt = source["receivedAt"];
	        this.category = source["category"];
	        this.ext = source["ext"];
	    }
	}
	export class SharedItem {
	    id: string;
	    name: string;
	    path: string;
	    size: number;
	    isDir: boolean;
	    fileCount: number;
	    category: string;
	    ext: string;
	
	    static createFrom(source: any = {}) {
	        return new SharedItem(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.name = source["name"];
	        this.path = source["path"];
	        this.size = source["size"];
	        this.isDir = source["isDir"];
	        this.fileCount = source["fileCount"];
	        this.category = source["category"];
	        this.ext = source["ext"];
	    }
	}
	export class NetOption {
	    name: string;
	    ip: string;
	    isVirtual: boolean;
	
	    static createFrom(source: any = {}) {
	        return new NetOption(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.name = source["name"];
	        this.ip = source["ip"];
	        this.isVirtual = source["isVirtual"];
	    }
	}
	export class AppState {
	    url: string;
	    localBaseURL: string;
	    localKey: string;
	    qrBase64: string;
	    selectedIP: string;
	    port: number;
	    token: string;
	    requireToken: boolean;
	    persistToken: boolean;
	    minimizeToTray: boolean;
	    soundEnabled: boolean;
	    saveDir: string;
	    vpnDetected: boolean;
	    networks: NetOption[];
	    shared: SharedItem[];
	    received: ReceivedFile[];
	    messages: ChatMessage[];
	    logs: LogEntry[];
	    connectedCount: number;
	    connectedLabel: string;
	
	    static createFrom(source: any = {}) {
	        return new AppState(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.url = source["url"];
	        this.localBaseURL = source["localBaseURL"];
	        this.localKey = source["localKey"];
	        this.qrBase64 = source["qrBase64"];
	        this.selectedIP = source["selectedIP"];
	        this.port = source["port"];
	        this.token = source["token"];
	        this.requireToken = source["requireToken"];
	        this.persistToken = source["persistToken"];
	        this.minimizeToTray = source["minimizeToTray"];
	        this.soundEnabled = source["soundEnabled"];
	        this.saveDir = source["saveDir"];
	        this.vpnDetected = source["vpnDetected"];
	        this.networks = this.convertValues(source["networks"], NetOption);
	        this.shared = this.convertValues(source["shared"], SharedItem);
	        this.received = this.convertValues(source["received"], ReceivedFile);
	        this.messages = this.convertValues(source["messages"], ChatMessage);
	        this.logs = this.convertValues(source["logs"], LogEntry);
	        this.connectedCount = source["connectedCount"];
	        this.connectedLabel = source["connectedLabel"];
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	
	
	
	

}

