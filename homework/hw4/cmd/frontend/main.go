package main

import (
	"encoding/json"
	"html/template"
	"log"
	"net/http"
	"os"
	"strings"
	"time"
)

type Order struct {
	ID          string    `json:"id"`
	UserID      string    `json:"user_id"`
	Amount      int64     `json:"amount"`
	Description string    `json:"description"`
	Status      string    `json:"status"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

type Account struct {
	ID        string    `json:"id"`
	UserID    string    `json:"user_id"`
	Balance   int64     `json:"balance"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

type server struct {
	apiBaseURL string
	client     *http.Client
}

func main() {
	port := os.Getenv("PORT")
	if port == "" {
		port = "3000"
	}

	apiBaseURL := os.Getenv("API_BASE_URL")
	if apiBaseURL == "" {
		apiBaseURL = "http://localhost:8080/api"
	}

	srv := &server{
		apiBaseURL: strings.TrimRight(apiBaseURL, "/"),
		client:     &http.Client{Timeout: 10 * time.Second},
	}

	http.HandleFunc("/", srv.indexHandler)
	http.HandleFunc("/api/orders", srv.ordersHandler)
	http.HandleFunc("/api/payments", srv.paymentsHandler)

	log.Printf("Frontend listening on port %s", port)
	log.Printf("API URL: %s", srv.apiBaseURL)

	if err := http.ListenAndServe(":"+port, nil); err != nil {
		log.Fatalf("Failed to start server: %v", err)
	}
}

func (s *server) indexHandler(w http.ResponseWriter, r *http.Request) {
	tmpl := template.Must(template.New("index").Parse(`
<!DOCTYPE html>
<html lang="ru">
<head>
    <meta charset="UTF-8">
    <meta name="viewport" content="width=device-width, initial-scale=1.0">
    <title>Гоzон - Интернет-магазин</title>
    <style>
        * { box-sizing: border-box; }
        body {
            margin: 0;
            font-family: -apple-system, BlinkMacSystemFont, 'Segoe UI', Roboto, sans-serif;
            background: #f8f9fa;
            color: #212529;
            line-height: 1.6;
        }
        .container {
            max-width: 1200px;
            margin: 0 auto;
            padding: 20px;
        }
        .header {
            background: #fff;
            box-shadow: 0 2px 4px rgba(0,0,0,0.1);
            padding: 20px 0;
            margin-bottom: 30px;
        }
        .header h1 {
            margin: 0;
            color: #007bff;
            font-size: 28px;
        }
        .grid {
            display: grid;
            grid-template-columns: 1fr 1fr;
            gap: 30px;
            margin-bottom: 30px;
        }
        .card {
            background: #fff;
            border-radius: 8px;
            box-shadow: 0 2px 4px rgba(0,0,0,0.1);
            padding: 25px;
        }
        .card h2 {
            margin-top: 0;
            color: #343a40;
            font-size: 20px;
        }
        .form-group {
            margin-bottom: 15px;
        }
        label {
            display: block;
            margin-bottom: 5px;
            font-weight: 500;
        }
        input, select, textarea {
            width: 100%;
            padding: 10px;
            border: 1px solid #ddd;
            border-radius: 4px;
            font-size: 14px;
        }
        button {
            background: #007bff;
            color: white;
            border: none;
            padding: 12px 20px;
            border-radius: 4px;
            cursor: pointer;
            font-size: 14px;
            font-weight: 500;
        }
        button:hover {
            background: #0056b3;
        }
        button:disabled {
            background: #6c757d;
            cursor: not-allowed;
        }
        .result {
            margin-top: 15px;
            padding: 10px;
            border-radius: 4px;
            font-family: monospace;
            font-size: 12px;
            white-space: pre-wrap;
        }
        .success {
            background: #d4edda;
            color: #155724;
            border: 1px solid #c3e6cb;
        }
        .error {
            background: #f8d7da;
            color: #721c24;
            border: 1px solid #f5c6cb;
        }
        .info {
            background: #d1ecf1;
            color: #0c5460;
            border: 1px solid #bee5eb;
        }
        .orders-list {
            margin-top: 20px;
        }
        .order-item {
            background: #f8f9fa;
            border: 1px solid #dee2e6;
            border-radius: 4px;
            padding: 15px;
            margin-bottom: 10px;
        }
        .order-status {
            display: inline-block;
            padding: 4px 8px;
            border-radius: 4px;
            font-size: 12px;
            font-weight: 500;
        }
        .status-NEW { background: #fff3cd; color: #856404; }
        .status-FINISHED { background: #d4edda; color: #155724; }
        .status-CANCELLED { background: #f8d7da; color: #721c24; }
        .notifications {
            position: fixed;
            top: 20px;
            right: 20px;
            z-index: 1000;
            max-width: 400px;
        }
        .notification {
            background: #fff;
            border-left: 4px solid #007bff;
            box-shadow: 0 4px 6px rgba(0,0,0,0.1);
            padding: 15px;
            margin-bottom: 10px;
            border-radius: 4px;
            animation: slideIn 0.3s ease-out;
        }
        .notification.success {
            border-left-color: #28a745;
        }
        .notification.error {
            border-left-color: #dc3545;
        }
        .notification-title {
            font-weight: 600;
            margin-bottom: 5px;
        }
        .notification-message {
            font-size: 14px;
            color: #6c757d;
        }
        .ws-status {
            position: fixed;
            bottom: 20px;
            right: 20px;
            background: #fff;
            padding: 8px 12px;
            border-radius: 20px;
            box-shadow: 0 2px 4px rgba(0,0,0,0.1);
            font-size: 12px;
            display: flex;
            align-items: center;
            gap: 8px;
        }
        .ws-indicator {
            width: 8px;
            height: 8px;
            border-radius: 50%;
            background: #dc3545;
        }
        .ws-indicator.connected {
            background: #28a745;
        }
        @keyframes slideIn {
            from {
                transform: translateX(100%);
                opacity: 0;
            }
            to {
                transform: translateX(0);
                opacity: 1;
            }
        }
        @media (max-width: 768px) {
            .grid {
                grid-template-columns: 1fr;
            }
            .notifications {
                left: 20px;
                right: 20px;
                max-width: none;
            }
        }
    </style>
</head>
<body>
    <div class="header">
        <div class="container">
            <h1>Гоzон - Интернет-магазин</h1>
        </div>
    </div>
    
    <div class="container">
        <div class="grid">
            <div class="card">
                <h2>Создание заказа</h2>
                <form id="orderForm">
                    <div class="form-group">
                        <label for="orderUserId">ID пользователя:</label>
                        <input type="text" id="orderUserId" value="user1" required>
                    </div>
                    <div class="form-group">
                        <label for="orderAmount">Сумма:</label>
                        <input type="number" id="orderAmount" value="100" min="1" required>
                    </div>
                    <div class="form-group">
                        <label for="orderDescription">Описание:</label>
                        <textarea id="orderDescription" rows="3" required>Новый заказ</textarea>
                    </div>
                    <button type="submit">Создать заказ</button>
                </form>
                <div id="orderResult"></div>
            </div>
            
            <div class="card">
                <h2>Управление счетом</h2>
                <form id="accountForm">
                    <div class="form-group">
                        <label for="accountUserId">ID пользователя:</label>
                        <input type="text" id="accountUserId" value="user1" required>
                    </div>
                    <div class="form-group">
                        <label for="accountAction">Действие:</label>
                        <select id="accountAction">
                            <option value="create">Создать счет</option>
                            <option value="topup">Пополнить счет</option>
                            <option value="balance">Проверить баланс</option>
                        </select>
                    </div>
                    <div class="form-group" id="amountGroup" style="display: none;">
                        <label for="topupAmount">Сумма пополнения:</label>
                        <input type="number" id="topupAmount" value="500" min="1">
                    </div>
                    <button type="submit">Выполнить</button>
                </form>
                <div id="accountResult"></div>
            </div>
        </div>
        
        <div class="card">
            <h2>Заказы пользователя</h2>
            <form id="listOrdersForm">
                <div class="form-group">
                    <label for="listUserId">ID пользователя:</label>
                    <input type="text" id="listUserId" value="user1" required>
                </div>
                <button type="submit">Показать заказы</button>
            </form>
            <div id="ordersList" class="orders-list"></div>
        </div>
    </div>

    <div id="notifications" class="notifications"></div>
    
    <div class="ws-status">
        <div id="wsIndicator" class="ws-indicator"></div>
        <span id="wsStatusText">WebSocket: отключен</span>
    </div>

    <script>
        let ws = null;
        let reconnectInterval = null;
        
        function connectWebSocket() {
            const userId = document.getElementById('orderUserId').value;
            const wsUrl = 'ws://localhost:8080/ws?user_id=' + userId;
            
            try {
                ws = new WebSocket(wsUrl);
                
                ws.onopen = function() {
                    console.log('WebSocket connected');
                    updateWSStatus(true);
                    if (reconnectInterval) {
                        clearInterval(reconnectInterval);
                        reconnectInterval = null;
                    }
                };
                
                ws.onmessage = function(event) {
                    const data = JSON.parse(event.data);
                    if (data.type === 'payment_result') {
                        showNotification(data.data.success ? 'success' : 'error', 
                                        'Статус заказа изменен', 
                                        data.data.success ? 
                                            'Заказ #' + data.data.order_id + ' успешно оплачен' : 
                                            'Заказ #' + data.data.order_id + ' не удалось оплатить: ' + data.data.error);
                        
                        // Refresh orders list if visible
                        const listUserId = document.getElementById('listUserId').value;
                        if (listUserId === data.data.user_id) {
                            document.getElementById('listOrdersForm').dispatchEvent(new Event('submit'));
                        }
                    }
                };
                
                ws.onclose = function() {
                    console.log('WebSocket disconnected');
                    updateWSStatus(false);
                    if (!reconnectInterval) {
                        reconnectInterval = setInterval(connectWebSocket, 5000);
                    }
                };
                
                ws.onerror = function(error) {
                    console.error('WebSocket error:', error);
                    updateWSStatus(false);
                };
            } catch (error) {
                console.error('Failed to connect WebSocket:', error);
                updateWSStatus(false);
            }
        }
        
        function updateWSStatus(connected) {
            const indicator = document.getElementById('wsIndicator');
            const statusText = document.getElementById('wsStatusText');
            
            if (connected) {
                indicator.classList.add('connected');
                statusText.textContent = 'WebSocket: подключен';
            } else {
                indicator.classList.remove('connected');
                statusText.textContent = 'WebSocket: отключен';
            }
        }
        
        function showNotification(type, title, message) {
            const notifications = document.getElementById('notifications');
            const notification = document.createElement('div');
            notification.className = 'notification ' + type;
            notification.innerHTML = '<div class="notification-title">' + title + '</div>' +
                                   '<div class="notification-message">' + message + '</div>';
            
            notifications.appendChild(notification);
            
            setTimeout(() => {
                notification.style.opacity = '0';
                setTimeout(() => {
                    notifications.removeChild(notification);
                }, 300);
            }, 5000);
        }
        
        document.getElementById('accountAction').addEventListener('change', function() {
            const amountGroup = document.getElementById('amountGroup');
            amountGroup.style.display = this.value === 'topup' ? 'block' : 'none';
        });

        document.getElementById('orderForm').addEventListener('submit', async function(e) {
            e.preventDefault();
            const result = document.getElementById('orderResult');
            
            const data = {
                user_id: document.getElementById('orderUserId').value,
                amount: parseInt(document.getElementById('orderAmount').value),
                description: document.getElementById('orderDescription').value
            };
            
            try {
                const response = await fetch('/api/orders', {
                    method: 'POST',
                    headers: { 'Content-Type': 'application/json' },
                    body: JSON.stringify(data)
                });
                
                const resultData = await response.json();
                
                if (response.ok) {
                    result.className = 'result success';
                    result.textContent = 'Заказ создан: ' + JSON.stringify(resultData, null, 2);
                    showNotification('info', 'Заказ создан', 'Заказ #' + resultData.id + ' создан и ожидает оплаты');
                } else {
                    result.className = 'result error';
                    result.textContent = 'Ошибка: ' + JSON.stringify(resultData, null, 2);
                }
            } catch (error) {
                result.className = 'result error';
                result.textContent = 'Ошибка сети: ' + error.message;
            }
        });

        document.getElementById('accountForm').addEventListener('submit', async function(e) {
            e.preventDefault();
            const result = document.getElementById('accountResult');
            const action = document.getElementById('accountAction').value;
            const userId = document.getElementById('accountUserId').value;
            
            try {
                let response;
                
                if (action === 'create') {
                    response = await fetch('/api/payments', {
                        method: 'POST',
                        headers: { 'Content-Type': 'application/json' },
                        body: JSON.stringify({ user_id: userId })
                    });
                } else if (action === 'topup') {
                    const amount = parseInt(document.getElementById('topupAmount').value);
                    response = await fetch('/api/payments', {
                        method: 'POST',
                        headers: { 'Content-Type': 'application/json' },
                        body: JSON.stringify({ user_id: userId, amount: amount })
                    });
                } else if (action === 'balance') {
                    response = await fetch('/api/payments/accounts/' + userId);
                }
                
                const resultData = await response.json();
                
                if (response.ok) {
                    result.className = 'result success';
                    result.textContent = 'Успешно: ' + JSON.stringify(resultData, null, 2);
                } else {
                    result.className = 'result error';
                    result.textContent = 'Ошибка: ' + JSON.stringify(resultData, null, 2);
                }
            } catch (error) {
                result.className = 'result error';
                result.textContent = 'Ошибка сети: ' + error.message;
            }
        });

        document.getElementById('listOrdersForm').addEventListener('submit', async function(e) {
            e.preventDefault();
            const result = document.getElementById('ordersList');
            const userId = document.getElementById('listUserId').value;
            
            try {
                const response = await fetch('/api/orders?user_id=' + userId);
                const orders = await response.json();
                
                if (response.ok) {
                    if (orders.length === 0) {
                        result.innerHTML = '<div class="result info">Заказы не найдены</div>';
                    } else {
                        let html = '';
                        orders.forEach(order => {
                            const statusClass = 'status-' + order.status;
                            html += '<div class="order-item">';
                            html += '<strong>ID:</strong> ' + order.id + '<br>';
                            html += '<strong>Сумма:</strong> ' + order.amount + '<br>';
                            html += '<strong>Описание:</strong> ' + order.description + '<br>';
                            html += '<strong>Статус:</strong> <span class="order-status ' + statusClass + '">' + order.status + '</span><br>';
                            html += '<strong>Создан:</strong> ' + new Date(order.created_at).toLocaleString();
                            html += '</div>';
                        });
                        result.innerHTML = html;
                    }
                } else {
                    result.innerHTML = '<div class="result error">Ошибка: ' + JSON.stringify(orders, null, 2) + '</div>';
                }
            } catch (error) {
                result.innerHTML = '<div class="result error">Ошибка сети: ' + error.message + '</div>';
            }
        });
        
        // Initialize WebSocket connection
        connectWebSocket();
        
        // Reconnect when user ID changes
        document.getElementById('orderUserId').addEventListener('change', function() {
            if (ws) {
                ws.close();
            }
            connectWebSocket();
        });
    </script>
</body>
</html>
`))

	tmpl.Execute(w, nil)
}

func (s *server) ordersHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method == "POST" {
		s.forwardRequest(w, r, s.apiBaseURL+"/orders")
	} else {
		s.forwardRequest(w, r, s.apiBaseURL+"/orders?"+r.URL.RawQuery)
	}
}

func (s *server) paymentsHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method == "POST" {
		action := r.URL.Query().Get("action")
		if action == "topup" {
			s.forwardRequest(w, r, s.apiBaseURL+"/payments/accounts/topup")
		} else {
			s.forwardRequest(w, r, s.apiBaseURL+"/payments/accounts")
		}
	} else {
		userID := strings.TrimPrefix(r.URL.Path, "/api/payments/accounts/")
		s.forwardRequest(w, r, s.apiBaseURL+"/payments/accounts/"+userID)
	}
}

func (s *server) forwardRequest(w http.ResponseWriter, r *http.Request, url string) {
	req, err := http.NewRequestWithContext(r.Context(), r.Method, url, r.Body)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	for key, values := range r.Header {
		for _, value := range values {
			req.Header.Add(key, value)
		}
	}

	resp, err := s.client.Do(req)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()

	for key, values := range resp.Header {
		for _, value := range values {
			w.Header().Add(key, value)
		}
	}

	w.WriteHeader(resp.StatusCode)
	json.NewEncoder(w).Encode(json.NewDecoder(resp.Body))
}
